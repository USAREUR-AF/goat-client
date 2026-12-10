package innermesh

import (
	"os"
	"testing"

	"github.com/USAREUR-AF/goat-client/internal/bundle"
)

func TestApplyPqMlkem(t *testing.T) {
	cases := []struct {
		name            string
		cfg             Config
		enabled, strict string
	}{
		{"off leaves both unset", Config{}, "", ""},
		{"enabled", Config{PqMlkemEnabled: true}, "true", ""},
		{"strict", Config{PqMlkemEnabled: true, PqMlkemStrict: true}, "true", "true"},
		{"strict implies enabled", Config{PqMlkemStrict: true}, "true", "true"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			unsetForTest(t)
			if err := applyPqMlkem(tc.cfg); err != nil {
				t.Fatal(err)
			}
			if got := os.Getenv(envPqMlkemEnabled); got != tc.enabled {
				t.Errorf("%s = %q, want %q", envPqMlkemEnabled, got, tc.enabled)
			}
			if got := os.Getenv(envPqMlkemStrict); got != tc.strict {
				t.Errorf("%s = %q, want %q", envPqMlkemStrict, got, tc.strict)
			}
		})
	}
}

// unsetForTest starts a case with neither variable set and nothing recorded
// as set by a bundle, and restores the environment afterwards.
func unsetForTest(t *testing.T) {
	t.Helper()
	t.Setenv(envPqMlkemEnabled, "")
	t.Setenv(envPqMlkemStrict, "")
	os.Unsetenv(envPqMlkemEnabled)
	os.Unsetenv(envPqMlkemStrict)
	pqMlkemEnv.enabled, pqMlkemEnv.strict = envOverride{}, envOverride{}
}

// A later profile with ML-KEM off clears what an earlier bundle set.
func TestApplyPqMlkemClearsWhatItSet(t *testing.T) {
	unsetForTest(t)
	if err := applyPqMlkem(Config{PqMlkemEnabled: true, PqMlkemStrict: true}); err != nil {
		t.Fatal(err)
	}
	if err := applyPqMlkem(Config{PqMlkemEnabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, ok := os.LookupEnv(envPqMlkemStrict); ok {
		t.Errorf("%s still set after a profile without strict", envPqMlkemStrict)
	}
	if err := applyPqMlkem(Config{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := os.LookupEnv(envPqMlkemEnabled); ok {
		t.Errorf("%s still set after a profile with ML-KEM off", envPqMlkemEnabled)
	}
}

// A value the daemon was started with stays when the bundle leaves ML-KEM off.
func TestApplyPqMlkemKeepsDaemonValue(t *testing.T) {
	unsetForTest(t)
	t.Setenv(envPqMlkemEnabled, "true")
	if err := applyPqMlkem(Config{}); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv(envPqMlkemEnabled); got != "true" {
		t.Errorf("%s = %q, want the daemon's true", envPqMlkemEnabled, got)
	}
}

func TestFromBundleCarriesPqMlkem(t *testing.T) {
	b := &bundle.EnrollmentBundle{InnerMeshSetup: bundle.InnerMeshSetup{
		ManagementURL:  "https://mgmt.example.internal",
		SetupKey:       "setup-key",
		PqMlkemEnabled: true,
		PqMlkemStrict:  true,
	}}
	c, err := FromBundle(b)
	if err != nil {
		t.Fatal(err)
	}
	if !c.PqMlkemEnabled || !c.PqMlkemStrict {
		t.Errorf("FromBundle dropped the ML-KEM settings: %+v", c)
	}
}

// On then off puts back the value the daemon was started with.
func TestApplyPqMlkemRestoresDaemonValue(t *testing.T) {
	unsetForTest(t)
	t.Setenv(envPqMlkemEnabled, "false")
	if err := applyPqMlkem(Config{PqMlkemEnabled: true}); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv(envPqMlkemEnabled); got != "true" {
		t.Fatalf("%s = %q after on, want true", envPqMlkemEnabled, got)
	}
	if err := applyPqMlkem(Config{}); err != nil {
		t.Fatal(err)
	}
	if got, ok := os.LookupEnv(envPqMlkemEnabled); !ok || got != "false" {
		t.Errorf("%s = %q (set %v) after off, want the daemon's false", envPqMlkemEnabled, got, ok)
	}
}
