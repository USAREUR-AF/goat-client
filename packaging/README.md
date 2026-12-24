# goat-client desktop packaging

Per-platform packagers for the goat-client desktop binaries:

| Dir              | Format    | Daemon launcher                                              | GUI launcher                     | Build tool         |
|------------------|-----------|--------------------------------------------------------------|----------------------------------|--------------------|
| `deb/`           | `.deb`    | systemd `goat-clientd.service`                               | XDG `.desktop` + icon            | `nfpm`             |
| `rpm/`           | `.rpm`    | systemd `goat-clientd.service`                               | XDG `.desktop` + icon            | `nfpm`             |
| `dmg/`           | `.dmg` + nested `.pkg`                              | launchd `LaunchDaemon`            | `.app` bundle in `/Applications` | `pkgbuild`+`hdiutil` |
| `msi/`           | `.msi` (WiX), `.exe` (NSIS fallback) | [Windows startup limitations](#install-round-trip-checks) | Start Menu + Desktop shortcuts | `wix` (v4) or `makensis` |
| `deb-headless/`  | `.deb`    | systemd `goat-clientd-headless.service`                     | — (daemon only)                  | `nfpm`             |
| `rpm-headless/`  | `.rpm`    | systemd `goat-clientd-headless.service`                     | — (daemon only)                  | `nfpm`             |

Every packager assumes `cmd/goat-clientd` (system daemon) and `cmd/goat-client`
(Fyne GUI) are built and dropped under `dist/<goos>_<goarch>/` before packaging
runs; the CI release matrix does that step.

## Install layout

These paths describe the packaging files. Check the [service prerequisites](../README.md#install-a-desktop-package)
before you use them. Confirm the actual paths with the distributor.

| Logical path        | Linux                                 | macOS                                    | Windows                                |
|---------------------|---------------------------------------|------------------------------------------|----------------------------------------|
| Daemon binary       | `/usr/bin/goat-clientd`               | `/usr/local/bin/goat-clientd`            | `%ProgramFiles%\goat-client\goat-clientd.exe` |
| GUI binary          | `/usr/bin/goat-client`                | `/Applications/goat-client.app`          | `%ProgramFiles%\goat-client\goat-client.exe`  |
| Service launcher    | `/{lib,usr/lib}/systemd/system/goat-clientd.service` | `/Library/LaunchDaemons/io.dlf-dds.goat-clientd.plist` | WiX service entry (incompatible), none for NSIS | <!-- oss-allow: existing app identifier -->
| GUI launcher        | `/usr/share/applications/goat-client.desktop` | `.app` bundle (above)             | Start Menu + Desktop shortcuts (MSI) |
| Operator config env | `/etc/{default,sysconfig}/goat-client` | (none — flags only on launchd plist)    | Service `Arguments=` (MSI)             |
| Bundle drop dir     | `/var/lib/goat-client`                | `/Library/Application Support/goat-client` | `%ProgramData%\goat-client`         |
| IPC socket / pipe   | `/run/goat-client/ipc.sock`           | `/var/run/goat-client/ipc.sock`          | `\\.\pipe\goat-clientd` (daemon default) |
| Logs                | `/var/log/goat-client/`               | `/var/log/goat-client/`                  | Console or distributor's wrapper |

The daemon listens on the IPC socket / pipe; the GUI talks to it via JSON-RPC
(method set in `internal/ipc/`).

## v0.2 mode selection at install time

goat-client v0.2 supports three modes (wg-cp0-only / netbird-only /
combined). The mode is persisted to a small `config.toml` that the
daemon reads on start-up; each packager has a way to seed it at install:

| Format | Mode argument | Persisted at |
|--------|---------------|--------------|
| deb    | `GOAT_MODE=combined apt install ./goat-client_*.deb` (or edit `/etc/default/goat-client`, then reinstall) | `/etc/goat-client/config.toml` |
| rpm    | `GOAT_MODE=combined dnf install goat-client-*.rpm` (or edit `/etc/sysconfig/goat-client`, then reinstall) | `/etc/goat-client/config.toml` |
| dmg    | `sudo installer -pkg goat-client.pkg -target / GOAT_MODE=combined` (env passed through to postinstall) | `/Library/Application Support/goat-client/config.toml` |
| msi    | `msiexec /qn /i goat-client.msi GOATMODE=combined` | `%ProgramData%\goat-client\config.toml` |

The default if no mode is specified is `combined`. Operators can switch
modes at runtime without reinstalling via `goat-client setmode <mode>`.

## Driving each packager

### deb / rpm — `nfpm` (linux)

Start in the repository root on Linux amd64. Install nFPM, `envsubst`
and the [desktop build prerequisites](../README.md#build-from-source).
The desktop GUI requires CGO. For desktop DEB and RPM installations,
check that the target system provides `libGL.so.1` for the GLX backend
(`libgl1` on Debian and Ubuntu; `mesa-libGL` or `libglvnd-glx` on Fedora
and RHEL). The desktop DEB declares only `libc6` and the desktop RPM
declares only `glibc` and `shadow-utils`, so package installation alone
does not confirm that the GUI can start.

Before deploying a package, check the
[desktop service flags](../README.md#build-from-source) and configure
[enrollment trust](../README.md#desktop-enrollment-trust).
The headless RPM also passes unsupported flags and uses `Type=notify`.
Install a compatible unit and follow the [headless RPM service checks](../docs/quickstart.md#2-end-user-installs-goat-client)
before enrollment. The headless DEB uses `Type=simple`.

```sh
mkdir -p dist/linux_amd64 dist/linux_amd64-headless
GOOS=linux GOARCH=amd64 CGO_ENABLED=1 go build -trimpath -buildvcs=false -o dist/linux_amd64/goat-clientd ./cmd/goat-clientd
GOOS=linux GOARCH=amd64 CGO_ENABLED=1 go build -trimpath -buildvcs=false -o dist/linux_amd64/goat-client ./cmd/goat-client

# For the headless package, build the daemon a second time with the
# headless build tag and drop into dist/linux_${GOARCH}-headless/.
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 \
    go build -tags headless -trimpath -buildvcs=false \
    -o dist/linux_amd64-headless/goat-clientd ./cmd/goat-clientd

# Then package.
GOARCH=amd64 VERSION=0.0.1 packaging/build-linux-pkg.sh deb
GOARCH=amd64 VERSION=0.0.1 packaging/build-linux-pkg.sh rpm
GOARCH=amd64 VERSION=0.0.1 packaging/build-linux-pkg.sh deb-headless
GOARCH=amd64 VERSION=0.0.1 packaging/build-linux-pkg.sh rpm-headless
```

The wrapper envsubst's `${GOARCH}` / `${VERSION}` into the nfpm YAML before
invoking nfpm — necessary because nfpm v2 only expands env vars in scalar
fields (`arch:`, `version:`), not in `contents.src` globs. Smoke-validated
at `nfpm` v2.46.

### dmg — `pkgbuild` + `hdiutil` (macOS)

```sh
# Build for both arches if you want a universal app.
GOOS=darwin GOARCH=arm64 CGO_ENABLED=1 \
    go build -trimpath -o dist/darwin_arm64/goat-clientd ./cmd/goat-clientd
GOOS=darwin GOARCH=arm64 CGO_ENABLED=1 \
    go build -trimpath -o dist/darwin_arm64/goat-client  ./cmd/goat-client

# Then package.
VERSION=0.0.1 GOARCH=arm64 ./packaging/dmg/build-dmg.sh
```

The build script wraps the `.app` bundle inside a `.pkg` (so the LaunchDaemon
postinstall runs) and then wraps the `.pkg` inside a `.dmg` with a drag-to-
`/Applications` shortcut. Operators who only want the GUI can drag-drop;
operators who want the system daemon double-click the `.pkg`.

**Codesign + notarize** happen automatically when the env vars
`APPLE_DEVELOPER_ID` (codesign identity) and `APPLE_NOTARY_PROFILE`
(`xcrun notarytool store-credentials` profile name) are set. Engineering
builds skip both — the `.dmg` ships unsigned and Gatekeeper will refuse to
launch it without `xattr -d com.apple.quarantine` first.

### msi — `wix` v4 (Windows, primary) or `makensis` (fallback)

```powershell
# Build the daemon + GUI on a Windows runner.
# Use the Windows C compiler from the native release build.
$env:CGO_ENABLED=1
$env:GOOS='windows'; $env:GOARCH='amd64'
go build -trimpath -buildvcs=false -o dist\windows_amd64\goat-clientd.exe .\cmd\goat-clientd
go build -trimpath -buildvcs=false -o dist\windows_amd64\goat-client.exe  .\cmd\goat-client

# Vendor wintun.dll (download from wintun.net at the pinned version).
# (Details in .github/workflows/release.yml.)

# Then package — primary path (real .msi, GP/SCCM friendly).
.\packaging\msi\build-msi.ps1 -Version 0.0.1 -Arch amd64

# OR fallback path (self-extracting .exe, mirrors netbird's installer).
$env:GOAT_VERSION='0.0.1'
makensis /DARCH=amd64 packaging\msi\installer.nsis
```

**Authenticode signing** runs automatically when `WINDOWS_SIGNING_CERT_PATH`
+ `WINDOWS_SIGNING_CERT_PASSWORD` are set.

## Install round-trip checks

Use a clean test machine for each package. Before installation, confirm
the [trust file](../README.md#desktop-enrollment-trust) and read the
[desktop prerequisites](../README.md#install-a-desktop-package).
If a prerequisite is missing, stop the test.

- **Linux desktop DEB and RPM.** Obtain a compatible unit before installation.
  After installation, put the approved unit in `/etc/systemd/system/goat-clientd.service`
  and check local overrides. Run `sudo systemctl daemon-reload && sudo systemctl restart goat-clientd && systemctl is-active goat-clientd`.
- **Linux headless.** For the RPM, [replace the headless unit, reload systemd and restart the daemon](../docs/quickstart.md#2-end-user-installs-goat-client).
  For both formats, check `systemctl is-active goat-clientd-headless`.
- **macOS.** Use a package with a compatible LaunchDaemon. Run
  `sudo launchctl print system/io.dlf-dds.goat-clientd` and confirm a
  running `goat-clientd` process. The job can remain registered if startup fails. <!-- oss-allow: existing app identifier -->
- **Windows.** The bundled WiX and NSIS installers cannot start a working
  service with this daemon. Install the distributor's approved package.
  [Start the daemon](../docs/troubleshooting.md#windows) as the distributor directs.
  Confirm that `goat-clientd.exe` stays running.

If any step fails, stop the test. For each platform, run
[`goat-client status`](../docs/cli.md#status) under the daemon's account.
Use `--daemon-addr` with the actual socket or named pipe.
For headless packages, supply a separate client binary. Require a successful
reply with the expected mode and a tunnel state. If the client cannot
reach the daemon, the check fails.

After the check, stop the daemon and uninstall the package. Use
`dpkg -r goat-client` or `dnf remove goat-client` for Linux desktop
packages. For other packages, follow the distributor's removal instructions.

## Signing

Apple Developer ID and Authenticode signing run only when their environment
variables are set; otherwise both build scripts skip the signing block and
produce unsigned packages.

## License attribution

The systemd unit hardening flags, the WiX manifest structure, and the NSIS
installer flow are all derived from netbird upstream
(`netbird@.service`, `netbird.wxs`, `installer.nsis`). netbird is BSD-3-Clause;
attribution lives in `LICENSE.netbird-bsd3` + `NOTICE` at the repo root.
