# goat-client

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/figures/goat-client-dark.svg">
  <img src="docs/figures/goat-client-light.svg" width="760" alt="A bundle.cbor signed by an offline CA is dropped on the goat-client window; the goat-clientd daemon, in the mode chosen at install and switchable at runtime (wg-cp0-only, netbird-only or combined), brings up the wg-cp0 outer WireGuard tunnel, the inner NetBird mesh through the embedded client, or both; it runs on Linux, macOS, Windows, iOS, iPadOS and Android.">
</picture>

Cross-platform daemon + GUI for goat **wg-cp0 silent control plane** onboarding.

Consumes an [offline-CA-signed CBOR bundle](https://github.com/USAREUR-AF/goatcore/blob/main/docs/design/offline-enrollment.md) and brings up and maintains the wg-cp0 outer WireGuard tunnel, replacing the command-line ceremony (`bundle-create` on the operator side, `wg-cp0-bundle-apply` on the device) with a cross-platform app.

## Status

Three operating modes on every platform: `wg-cp0-only` (the outer tunnel alone), `netbird-only` (the inner mesh alone, through the embedded NetBird client from [USAREUR-AF/netbird](https://github.com/USAREUR-AF/netbird)) and `combined` (both tunnels in one process). The mode is chosen at install and can be switched at runtime. Release notes are in [CHANGELOG.md](CHANGELOG.md).

## Platforms

- Linux (amd64 / arm64) — Fyne desktop GUI + Go daemon (kernel WireGuard or wireguard-go)
- macOS (amd64 / arm64) — Fyne desktop GUI + Go daemon (wireguard-go)
- Windows (amd64 / arm64) — Fyne desktop GUI + Go daemon (wireguard.dll)
- iOS / iPadOS — gomobile-built daemon framework + Swift NEPacketTunnelProvider shell
- Android — gomobile-built daemon AAR + Kotlin VpnService shell

## Install

This repository has no published desktop release yet. Get a package from your operator. A
plain build of this public checkout cannot accept a signed enrollment bundle
until the operator installs the [enrollment trust file](#desktop-enrollment-trust).

To try the build without enrolling a device, follow [Build from source](#build-from-source).
For future downloads, check the [releases page](https://github.com/USAREUR-AF/goat-client/releases)
and [verify the archive](#verifying-release-artifacts) before using it.

### Desktop enrollment trust

Before starting `goat-clientd`, verify the offline CA's public key with
your operator through a separate trusted channel. Install the ECDSA P-256
public key or certificate in [PEM format](internal/bundle/trust.go) as
`trust-roots.pem`. Keep the private key offline.

Give the service account read access. Allow only administrators to change
the file or its parent directory.

Before enrollment, check the service's actual startup command with the
distributor. Pass the verified file's absolute path to `goat-clientd`, for
example `--trust-roots=/etc/goat-client/trust-roots.pem` on Linux. Put the
flag before any positional argument. The [Windows installer](packaging/msi/goat-client.wxs)
puts `run` first. The daemon ignores flags after `run`, so appending
`--trust-roots` there leaves the default in effect.

Without a parsed flag, the daemon reads `trust-roots.pem` from the service
account's [configuration directory](internal/daemon/paths.go). It exits if
it cannot load the file. A running service can still be using a different
file. Confirm that the effective path points to the file you verified.
Restart the service after replacing the file.

### Install a desktop package

Use a package built for your platform and deployment. Confirm its origin with
your operator before installation. A desktop archive contains the daemon
and GUI. Extracting it does not register a system service.
Before installing on Linux, get a compatible desktop service unit from
the distributor. The bundled DEB and RPM units pass unsupported flags and
use `Type=notify`. The daemon never sends the `READY=1` signal that systemd
expects. The replacement needs supported flags and a compatible service
type, such as `Type=simple`. Confirm the trust file, service account,
socket path and bundle path with the operator.

On macOS, the bundled launchd plist passes `--bundle-dir`, `--ipc-socket`
and `--log-file`. The daemon rejects these flags. Ask the distributor
for a package with a compatible launch daemon before installing.
`launchctl print` shows registration even if startup fails. Check for
a running process and confirm the client can reach it before enrollment.

On Windows, the bundled WiX and NSIS installers do not produce a working
service with the current daemon: `goat-clientd` does not implement the
Windows Service Control Manager API or `service` subcommands, the WiX
manifest puts `run` before its flags (so trailing flags are ignored),
and the named pipe uses owner-only access (`LocalSystem` vs. an
interactive desktop user). Ask the distributor for a compatible Windows
package and confirm how the daemon is started before installing.

On Linux, replace the package filename below with the actual path. Package
installation can start the bundled unit and still report success if the
service fails. Complete the Linux steps below the table before enrollment.

| Platform | Install the approved package | After installation |
|---|---|---|
| Debian or Ubuntu | `sudo apt install ./goat-client.deb` | Complete the Linux steps below. |
| Fedora or RHEL | `sudo dnf install ./goat-client.rpm` | Complete the Linux steps below. |
| macOS | Open the disk image and run its signed `.pkg` installer. | `sudo launchctl print system/io.dlf-dds.goat-clientd` and confirm a running `goat-clientd` process |
| Windows | Run the distributor's approved installer as an administrator. | Start `goat-clientd.exe` as documented by the distributor (the current daemon has no Windows SCM handler; see [troubleshooting](docs/troubleshooting.md#windows)) and confirm a running `goat-clientd` process |

If the operating system rejects the package, stop and contact the
distributor.

**Linux desktop after installation**

1. Have the administrator install the approved replacement as
   `/etc/systemd/system/goat-clientd.service`. Preserve any local settings
   and check the file and any local overrides with
   `systemctl cat goat-clientd`. Stop if they conflict with the approved
   settings.
2. Reload systemd, restart the service and check it in order.

   ```bash
   sudo systemctl daemon-reload &&
   sudo systemctl restart goat-clientd &&
   systemctl is-active goat-clientd
   ```

3. If a step fails, stop and contact the distributor. An active service
   alone does not confirm enrollment.

### Desktop connection on Linux and macOS

The packaged desktop launcher starts `goat-client` with no arguments (the GUI has no socket setting), so it dials `unix:///var/run/goat-clientd.sock`.
Without `--socket`, `goat-clientd` uses a per-user default path (`$XDG_RUNTIME_DIR/goat-clientd.sock`, `~/.goat-client/goat-clientd.sock`, or `/tmp/goat-clientd.sock`) that the packaged launcher cannot reach.
To use the packaged launcher directly, the replacement unit must pass `--socket=/var/run/goat-clientd.sock` and the service account must be able to create that socket.
If the approved unit uses another path, such as `--socket=/run/goat-client/ipc.sock`, launch `goat-client` from the command line with `--daemon-addr=unix:///run/goat-client/ipc.sock`.
Confirm the address with the distributor before starting the app.

The Unix socket is private to its owner (mode `0600`). A normal desktop
session under another account cannot use the Linux service running as
`goat-client` or the macOS LaunchDaemon running as `root`. Use the app
only when the distributor supports a session under the same account as
the daemon. Keep the socket private. If the accounts or paths differ,
stop and ask the operator to perform enrollment through an authorized
client or the first-import procedure below.

## First run

Confirm the service is running. For first enrollment, use one of these
methods. For a replacement, follow the [profile instructions](docs/quickstart.md#replace-a-bundle).

1. **Desktop app.** Open **Bundle**, choose the file, check its details
   and click **Apply**. Confirm the import succeeded. Click **Connect**
   if disconnected, then check **Status** for a recent handshake.

2. **Manual drop for an empty profile store.** Have the operator verify
   the signed bundle and its validity period before copying it. Legacy
   migration can activate an expired bundle. If in doubt, stop and
   request a fresh bundle. Check the configured
   bundle path and account permissions in the [manual import steps](docs/quickstart.md#3b-manual-drop-headless--scripted).
   A successful import creates an active profile. Copying another file
   to the same path and restarting cannot replace that profile.

   | Platform | Bundle path                                              | Restart command                                              |
   |----------|----------------------------------------------------------|--------------------------------------------------------------|
   | Linux desktop| `/var/lib/goat-client/bundle.cbor`                       | `sudo systemctl restart goat-clientd`                        |
   | Linux headless| `/var/lib/goat-client/bundle.cbor`                       | `sudo systemctl restart goat-clientd-headless`                        |
   | macOS    | `/Library/Application Support/goat-client/bundle.cbor`   | `sudo launchctl kickstart -k system/io.dlf-dds.goat-clientd` | <!-- oss-allow: existing app identifier -->
   | Windows  | `%ProgramData%\goat-client\bundle.cbor`                  | Restart the `goat-clientd.exe` process (or the distributor's service wrapper) |

   On Windows, `%ProgramData%\goat-client\bundle.cbor` applies only when the
   service passes `--bundle` before any positional argument; otherwise
   `goat-clientd` falls back to `%APPDATA%\goat-client\bundle.cbor` under
   the service account.

The daemon writes status and handshake details to stdout/stderr (captured by `journalctl -u goat-clientd` on Linux, redirected by launchd to `/var/log/goat-client/goat-clientd.{stdout,stderr}.log` on macOS, or printed to the elevated console on Windows unless redirected by a service wrapper). See [docs/quickstart.md](docs/quickstart.md) for the operator → end-user end-to-end walk and [docs/troubleshooting.md](docs/troubleshooting.md) when something doesn't come up.

## CLI (`goat-client`)

The same `goat-client` binary that launches the GUI is also a command-line tool — handy for headless boxes (no GUI), ops scripts, and quick status checks. It talks to the running daemon over the local IPC socket and exits.

```bash
goat-client status        # mode, tunnel state, bundle metadata, byte counters, last handshake
goat-client connect       # bring the active mode's tunnel(s) up (idempotent)
goat-client disconnect    # tear them down
goat-client getmode       # print the active v0.2 mode
goat-client setmode <wg-cp0-only|netbird-only|combined>   # switch mode at runtime
```

The Linux headless packages install only `goat-clientd`. Follow the
[manual import steps](docs/quickstart.md#3b-manual-drop-headless--scripted)
for first enrollment. The `goat-client status` command requires the
separate client binary.

**One-shot import is for an empty profile store only.** The daemon processes
`--import-bundle` before loading the active profile. For a replacement,
follow the [profile instructions](docs/quickstart.md#replace-a-bundle).

For a one-shot first import, stop the service. Run
`goat-clientd --import-bundle` with the bundle filename as the service
account (`goat-client` in the Linux packages). Use the service's trust
and storage settings. Give that account read access to the input file
and write access to its profile directory. Running as root can leave
the service unable to read the private profile file (mode `0600`).
After a successful import, start the service and verify the connection.
Import can succeed even if the initial connection fails.

Full subcommand reference, output fields, exit codes, and `--daemon-addr` override: **[docs/cli.md](docs/cli.md)**.

## Verifying release artifacts

Use this example only after the [release workflow](.github/workflows/release.yml)
has published the Linux amd64 archive, checksums and both Cosign bundles.
Set `RELEASE_TAG` to the exact `goat-client-v…` tag on the release page.
Use GitHub CLI and Cosign in an empty directory. If GitHub CLI requires
a login, check it with `gh auth status --hostname github.com`.

Run `cosign version` before you verify these legacy bundles. Use Cosign
2.6.5 or later in the 2.x series, or 3.1.3 or later in the 3.x series.
[Older versions](https://github.com/sigstore/cosign/security/advisories/GHSA-fx35-mq7g-6g98)
can skip the certificate identity and issuer checks.

```bash
(
  set -e
  repo=USAREUR-AF/goat-client
  tag=${RELEASE_TAG:?Set RELEASE_TAG to a published tag}
  archive=goat-client-linux-amd64.tar.gz
  for asset in "$archive" SHA256SUMS; do
    gh release download "$tag" --repo "$repo" \
      --pattern "$asset" --pattern "$asset.cosign-bundle"
    cosign verify-blob \
      --bundle "$asset.cosign-bundle" \
      --certificate-identity "https://github.com/$repo/.github/workflows/release.yml@refs/tags/$tag" \
      --certificate-oidc-issuer https://token.actions.githubusercontent.com \
      "$asset"
  done
)
```

Continue only if Cosign reports `Verified OK` for **both** files. On Linux,
run `sha256sum --check --ignore-missing SHA256SUMS` in the same directory.
Confirm the line for your archive ends in `OK` before extracting it.

## License

Apache 2.0 (see [LICENSE](LICENSE)). Forked from netbird's BSD-3-Clause-licensed `client/` tree at upstream commit `3fc5a8d4a1fe308ff1068764a09b90b0859ab8fe` (see [NOTICE](NOTICE) and [LICENSE.netbird-bsd3](LICENSE.netbird-bsd3) for attribution + license preservation).

## Build from source

Start at the repository root with Go 1.26.0 or later (see [go.mod](go.mod)).
For a native Linux amd64 desktop build, use a C compiler, `pkg-config` and
the [graphics development packages](.github/workflows/release.yml) for Fyne.
On Ubuntu these include `libgl1-mesa-dev`, `xorg-dev`, `libxkbcommon-dev`,
`libwayland-dev` and `libxxf86vm-dev`.

```bash
mkdir -p dist/linux_amd64
GOOS=linux GOARCH=amd64 CGO_ENABLED=1 go build -trimpath -buildvcs=false -o dist/linux_amd64/goat-clientd ./cmd/goat-clientd
GOOS=linux GOARCH=amd64 CGO_ENABLED=1 go build -trimpath -buildvcs=false -o dist/linux_amd64/goat-client ./cmd/goat-client
```

Check that `dist/linux_amd64/` contains both `goat-clientd` and `goat-client`.
With nFPM 2.46 and `envsubst` installed, build a local test package.
The version below labels the local build.

```bash
GOARCH=amd64 VERSION=0.0.1 packaging/build-linux-pkg.sh deb
```

Look for the `.deb` under `dist/`. See [desktop packaging](packaging/README.md)
for RPM, macOS, Windows and headless builds. The GUI needs CGO and the
target platform's native graphics toolchain.

The desktop [DEB](packaging/deb/systemd/goat-clientd.service) and
[RPM](packaging/rpm/systemd/goat-clientd.service) service files pass
`--bundle-dir`, `--ipc-socket` and `--log-file`. The current
[daemon](cmd/goat-clientd/main.go) rejects these flags. Use the local
packages to check their contents. Deployments need a compatible service
configuration and the [desktop trust file](#desktop-enrollment-trust).

For server TLS, a public build uses the system roots. If your servers use
a private CA, add its root certificate to
[`internal/ipc/grpc/trust/`](internal/ipc/grpc/trust/README.md) before building.

For mobile enrollment, add the bundle-signing public keys to
[`anchors.yaml`](internal/trustanchor/anchors.yaml) and run
`go generate ./internal/trustanchor` before building. This embeds the public
keys in the mobile build. The desktop daemon still needs its PEM file.

### iOS

iOS shell + gomobile facade live under [`mobile/ios/`](mobile/ios/README.md). Build the xcframework + Xcode project for iOS Simulator (no Apple Developer Program needed):

```bash
./mobile/ios/scripts/build-xcframework.sh   # gomobile bind → mobile/ios/GoatClientSDK.xcframework
( cd mobile/ios/Shell && xcodegen generate ) # project.yml → GoatClient.xcodeproj
xcodebuild -project mobile/ios/Shell/GoatClient.xcodeproj \
  -scheme GoatClient -destination 'platform=iOS Simulator,name=iPhone 15'
```

### Android

```bash
( cd mobile/android/GoatClientSDK && \
  gomobile bind -target=android -androidapi=24 \
    -javapkg=io.dlf_dds.goat_client.gomobile -o ../Shell/app/libs/goat-client.aar . )
( cd mobile/android/Shell && ./gradlew :app:assembleDebug )   # APK at app/build/outputs/apk/
```

## Documentation

- [`docs/quickstart.md`](docs/quickstart.md) — operator → end-user → tunnel up.
- [`docs/cli.md`](docs/cli.md) — the `goat-client` CLI: status / connect / disconnect / getmode / setmode, headless bundle import, exit codes.
- [`docs/troubleshooting.md`](docs/troubleshooting.md) — daemon won't start, bundle rejected, DNS broken.
- [`docs/qr-bundle.md`](docs/qr-bundle.md) — QR-encoded bundle codec for the mobile import flow.
- [`CONTRIBUTING.md`](CONTRIBUTING.md) — branch / commit / PR conventions.
- [`SECURITY.md`](SECURITY.md) — vulnerability reporting.

Design and decision records live in [USAREUR-AF/goatcore](https://github.com/USAREUR-AF/goatcore):

- [`docs/design/goat-client.md`](https://github.com/USAREUR-AF/goatcore/blob/main/docs/design/goat-client.md)
- [`docs/design/goat-client-distribution.md`](https://github.com/USAREUR-AF/goatcore/blob/main/docs/design/goat-client-distribution.md)
- [`docs/adr/0840-goat-client-cross-platform-daemon-gui.md`](https://github.com/USAREUR-AF/goatcore/blob/main/docs/adr/0840-goat-client-cross-platform-daemon-gui.md)
