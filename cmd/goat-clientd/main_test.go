package main

import (
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(wd, "go.mod")); err == nil {
			return wd
		}
		parent := filepath.Dir(wd)
		if parent == wd {
			t.Fatalf("go.mod not found above %s", wd)
		}
		wd = parent
	}
}

// extractSystemdExecArgs joins line-continued ExecStart= lines from a
// systemd unit and returns the argv slice (excluding the binary path
// and any trailing $ENV_VAR expansion).
func extractSystemdExecArgs(t *testing.T, content string) []string {
	t.Helper()
	lines := strings.Split(content, "\n")
	var execLine strings.Builder
	collecting := false
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if !collecting {
			if strings.HasPrefix(line, "ExecStart=") {
				collecting = true
				line = strings.TrimPrefix(line, "ExecStart=")
			} else {
				continue
			}
		}
		continued := strings.HasSuffix(line, `\`)
		line = strings.TrimSpace(strings.TrimSuffix(line, `\`))
		if execLine.Len() > 0 && line != "" {
			execLine.WriteByte(' ')
		}
		execLine.WriteString(line)
		if !continued {
			break
		}
	}
	fields := strings.Fields(execLine.String())
	if len(fields) < 2 {
		t.Fatalf("ExecStart missing or empty: %q", execLine.String())
	}
	var args []string
	for _, f := range fields[1:] {
		if strings.HasPrefix(f, "$") {
			continue
		}
		args = append(args, f)
	}
	return args
}

func TestPackagedSystemdUnitsValid(t *testing.T) {
	root := repoRoot(t)
	units := []struct {
		relPath         string
		wantSocket      string
		wantSocketGroup string
		wantHeadless    bool
	}{
		{
			relPath:         "packaging/deb/systemd/goat-clientd.service",
			wantSocket:      "/run/goat-client/ipc.sock",
			wantSocketGroup: "goat-client",
		},
		{
			relPath:         "packaging/rpm/systemd/goat-clientd.service",
			wantSocket:      "/run/goat-client/ipc.sock",
			wantSocketGroup: "goat-client",
		},
		{
			relPath:      "packaging/deb-headless/systemd/goat-clientd-headless.service",
			wantSocket:   "/run/goat-client/ipc.sock",
			wantHeadless: true,
		},
		{
			relPath:      "packaging/rpm-headless/systemd/goat-clientd-headless.service",
			wantSocket:   "/run/goat-client/ipc.sock",
			wantHeadless: true,
		},
	}

	for _, tc := range units {
		t.Run(tc.relPath, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(root, tc.relPath))
			if err != nil {
				t.Fatalf("read unit: %v", err)
			}
			content := strings.ReplaceAll(string(raw), "\r\n", "\n")

			if !strings.Contains(content, "\nType=simple\n") {
				t.Errorf("%s: missing Type=simple", tc.relPath)
			}
			if strings.Contains(content, "\nType=notify\n") {
				t.Errorf("%s: must not use Type=notify", tc.relPath)
			}
			if strings.Contains(content, "\nNotifyAccess=") {
				t.Errorf("%s: must not set NotifyAccess with Type=simple", tc.relPath)
			}
			if !strings.Contains(content, "\nSystemCallFilter=@system-service @resources @setuid\n") {
				t.Errorf("%s: missing Go-compatible SystemCallFilter=@system-service @resources @setuid", tc.relPath)
			}
			if !strings.Contains(content, "\nSystemCallErrorNumber=EPERM\n") {
				t.Errorf("%s: missing SystemCallErrorNumber=EPERM", tc.relPath)
			}

			args := extractSystemdExecArgs(t, content)
			var parsed daemonFlags
			fs := newFlagSet("goat-clientd", &parsed)
			fs.SetOutput(io.Discard)
			if err := fs.Parse(args); err != nil {
				t.Fatalf("%s: ExecStart args %v rejected by goat-clientd: %v", tc.relPath, args, err)
			}
			if fs.NArg() != 0 {
				t.Errorf("%s: unexpected positional args: %v", tc.relPath, fs.Args())
			}
			if parsed.socketPath != tc.wantSocket {
				t.Errorf("%s: --socket = %q, want %q", tc.relPath, parsed.socketPath, tc.wantSocket)
			}
			if parsed.socketGroup != tc.wantSocketGroup {
				t.Errorf("%s: --socket-group = %q, want %q", tc.relPath, parsed.socketGroup, tc.wantSocketGroup)
			}
			if parsed.headless != tc.wantHeadless {
				t.Errorf("%s: --headless = %v, want %v", tc.relPath, parsed.headless, tc.wantHeadless)
			}
			if parsed.bundlePath != "/var/lib/goat-client/bundle.cbor" {
				t.Errorf("%s: --bundle = %q, want /var/lib/goat-client/bundle.cbor", tc.relPath, parsed.bundlePath)
			}
			if parsed.trustRootsPath != "/etc/goat-client/trust-roots.pem" {
				t.Errorf("%s: --trust-roots = %q, want /etc/goat-client/trust-roots.pem", tc.relPath, parsed.trustRootsPath)
			}
		})
	}
}

func TestPackagedLaunchDaemonPlistValid(t *testing.T) {
	root := repoRoot(t)
	plistPath := filepath.Join(root, "packaging/dmg/launchd/io.dlf-dds.goat-clientd.plist")
	raw, err := os.ReadFile(plistPath)
	if err != nil {
		t.Fatalf("read plist: %v", err)
	}

	// Parse the plist XML to extract the <array> following <key>ProgramArguments</key>.
	dec := xml.NewDecoder(strings.NewReader(string(raw)))
	var args []string
	var inProgArgsKey, expectArray, inArray bool
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("parse plist xml: %v", err)
		}
		switch el := tok.(type) {
		case xml.StartElement:
			switch el.Name.Local {
			case "key":
				var k string
				if err := dec.DecodeElement(&k, &el); err != nil {
					t.Fatalf("decode key: %v", err)
				}
				inProgArgsKey = (k == "ProgramArguments")
				if inProgArgsKey {
					expectArray = true
				}
			case "array":
				if expectArray {
					inArray = true
					expectArray = false
				}
			case "string":
				if inArray {
					var s string
					if err := dec.DecodeElement(&s, &el); err != nil {
						t.Fatalf("decode arg: %v", err)
					}
					args = append(args, s)
				}
			}
		case xml.EndElement:
			if el.Name.Local == "array" && inArray {
				inArray = false
			}
		}
	}

	if len(args) < 2 {
		t.Fatalf("ProgramArguments missing or empty: %v", args)
	}
	var parsed daemonFlags
	fs := newFlagSet("goat-clientd", &parsed)
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args[1:]); err != nil {
		t.Fatalf("plist ProgramArguments %v rejected by goat-clientd: %v", args[1:], err)
	}
	if fs.NArg() != 0 {
		t.Errorf("plist unexpected positional args: %v", fs.Args())
	}
	if parsed.socketPath != "/var/run/goat-client/ipc.sock" {
		t.Errorf("plist --socket = %q, want /var/run/goat-client/ipc.sock", parsed.socketPath)
	}
	if parsed.socketGroup != "admin" {
		t.Errorf("plist --socket-group = %q, want admin", parsed.socketGroup)
	}
	if parsed.bundlePath != "/Library/Application Support/goat-client/bundle.cbor" {
		t.Errorf("plist --bundle = %q", parsed.bundlePath)
	}
	if parsed.trustRootsPath != "/Library/Application Support/goat-client/trust-roots.pem" {
		t.Errorf("plist --trust-roots = %q", parsed.trustRootsPath)
	}
	if parsed.configPath != "/Library/Application Support/goat-client/config.toml" {
		t.Errorf("plist --config = %q", parsed.configPath)
	}
}

func TestDesktopLinuxPackagesDeclareOpenGL(t *testing.T) {
	root := repoRoot(t)
	checks := []struct {
		relPath string
		wantDep string
	}{
		{"packaging/deb/nfpm.yaml", "- libgl1"},
		{"packaging/rpm/nfpm.yaml", "- mesa-libGL"},
	}
	for _, tc := range checks {
		raw, err := os.ReadFile(filepath.Join(root, tc.relPath))
		if err != nil {
			t.Fatalf("read %s: %v", tc.relPath, err)
		}
		if !strings.Contains(string(raw), tc.wantDep) {
			t.Errorf("%s: missing OpenGL runtime dependency %q", tc.relPath, tc.wantDep)
		}
	}
}
