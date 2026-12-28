# goat-client troubleshooting

Symptoms-first guide for the things that break between install and "tunnel up". If your problem isn't here, file an issue with `goat-clientd --version` output and the relevant log excerpt.

## Daemon won't start

Confirm the [enrollment trust file](../README.md#desktop-enrollment-trust)
is installed at the service's `--trust-roots` path before troubleshooting
startup. On Windows, also check the [Windows service note](#windows) below.

### Linux (systemd)

For headless packages, use `goat-clientd-headless` in both commands.

```bash
systemctl status goat-clientd
journalctl -u goat-clientd -n 200 --no-pager
```

Common log lines and what they mean:

- `permission denied` opening `/dev/net/tun` — the daemon lacks `CAP_NET_ADMIN` (packaged Linux systemd units run as `User=goat-client` with `AmbientCapabilities=CAP_NET_ADMIN`; check `systemctl cat goat-clientd` or `goat-clientd-headless` for overrides that dropped the capability).
- `failed to bind unix socket /run/goat-client/ipc.sock` — `/run/goat-client/` doesn't exist or has the wrong owner. The systemd unit creates it via `RuntimeDirectory=goat-client`; check the unit hasn't been edited.
- `bundle expired (NotAfter ...)` — see [bundle import rejected](#bundle-import-rejected).
- nothing in the journal at all — the unit didn't load. Check `systemctl cat goat-clientd` actually points at the binary the package installed (`/usr/bin/goat-clientd`).

### macOS (launchd)

```bash
sudo launchctl print system/io.dlf-dds.goat-clientd  # oss-allow: existing app identifier
sudo log show --predicate 'subsystem == "io.dlf-dds.goat-clientd"' --last 30m --info  # oss-allow: existing app identifier
sudo tail -n 100 /var/log/goat-client/goat-clientd.stderr.log /var/log/goat-client/goat-clientd.stdout.log
```

If `launchctl print` says `state = exited`, the daemon crashed at startup; the exit reason is in the unified log. The most common cause on first install is a permissions race against the launchd plist — `sudo launchctl kickstart -k system/io.dlf-dds.goat-clientd` re-launches and usually clears it. <!-- oss-allow: existing app identifier -->

### Windows

`goat-clientd` does not currently implement a Windows Service Control Manager (SCM) handler. On the WiX MSI, `Start-Service goat-clientd` and the installer's service start fail with SCM timeout (error 1053), and the NSIS `.exe` installer does not register a Windows service (see [README → Install a desktop package](../README.md#install-a-desktop-package)). Run `goat-clientd.exe` directly from an elevated shell with `--trust-roots` and `--bundle` instead:

```powershell
& "$env:ProgramFiles\goat-client\goat-clientd.exe" `
  --trust-roots="$env:ProgramData\goat-client\trust-roots.pem" `
  --bundle="$env:ProgramData\goat-client\bundle.cbor" `
  --config="$env:ProgramData\goat-client\config.toml"
```

If `goat-clientd.exe` exits immediately or fails to open the tunnel, check for a missing `wintun.dll` (vendored next to `goat-clientd.exe` by the installer) or AV/EDR holding the binary. Re-run the installer; if AV is the cause, allow-list `goat-clientd.exe` and `goat-client.exe` under `%ProgramFiles%\goat-client\`.

## Bundle import rejected

The GUI shows a red banner; the daemon log carries the rejection reason. Three buckets:

### "trust roots not loaded" / "no trust roots configured"

The daemon couldn't find the offline-CA trust root PEM at startup. Typical operator / service-unit locations (when passed via `--trust-roots`):

| Platform | Trust roots PEM                                                  |
|----------|------------------------------------------------------------------|
| Linux    | `/etc/goat-client/trust-roots.pem`                               |
| macOS    | `/Library/Application Support/goat-client/trust-roots.pem`       |
| Windows  | `%ProgramData%\goat-client\trust-roots.pem`                      |

Public packages do not ship a `trust-roots.pem`. Without a parsed
`--trust-roots` flag (placed before any positional argument), the daemon
defaults to `trust-roots.pem` in the service account's configuration directory
([`internal/daemon/paths.go`](../internal/daemon/paths.go)). Install the
operator-verified ECDSA P-256 PEM file (see
[README → Desktop enrollment trust](../README.md#desktop-enrollment-trust))
and restart the daemon. The PEM may contain multiple `PUBLIC KEY` or
`CERTIFICATE` blocks for an overlap window during CA rotation — see
[`internal/bundle/trust.go`](../internal/bundle/trust.go). (Embedded anchors
under [`internal/trustanchor/`](../internal/trustanchor/) apply to mobile
builds only.)

### "bundle expired (NotAfter <date>)" / "bundle not yet valid (NotBefore <date>)"

The bundle's validity window doesn't include the current system clock. Two causes:

1. The bundle is genuinely past its `not-after` — ask your operator to mint a fresh one. Bundles are short-lived by policy.
2. The system clock is wrong. Check `timedatectl` (Linux), `systemsetup -getusingnetworktime` (macOS), or `w32tm /query /status` (Windows). NTP-sync the box and retry.

### "signature verification failed" / "unknown CA" / "bundle malformed"

Either the bundle was tampered with in transit (treat as suspicious — verify the SHA256 with your operator over an out-of-band channel before re-importing) or the bundle was signed by a CA whose public key is not trusted by this installation. On desktop, verify the operator's `trust-roots.pem` file (see [README → Desktop enrollment trust](../README.md#desktop-enrollment-trust)); on mobile builds, the pinned keys come from [`internal/trustanchor/anchors.yaml`](../internal/trustanchor/anchors.yaml) (a public build pins none until a deployment adds its CA keys and rebuilds).

## Tunnel up but DNS broken

Symptom: `wg show wg-cp0` shows recent handshake + traffic, you can `ping <peer-internal-ip>` by IP, but `ping <peer-internal-hostname>` fails to resolve.

Per-platform DNS adapters (systemd-resolved / scutil / NRPT) shipped live in **v0.1.1** (PR #19). The daemon applies resolvers from `bundle.DNSServers` on `Connect` and clears them on `Disconnect`. If you're seeing this symptom:

- **On v0.1.0:** the adapters were stubs that accepted config without applying it. Upgrade to v0.1.1 or later.
- **On v0.1.1+:** the bundle may not carry any resolvers (operator-side mint omitted `--dns`), or the adapter failed to apply them. Check `goat-clientd` logs around the Connect attempt for `dns adapter: ...` lines. On Linux, confirm systemd-resolved is the active resolver (`resolvectl status wg-cp0`); on macOS, `scutil --dns | grep -A 5 wg-cp0`; on Windows, `Get-DnsClientNrptRule`.

**Workaround if a fix isn't immediate:** resolve manually. Either:

- Add an `/etc/hosts` entry (`%SystemRoot%\System32\drivers\etc\hosts` on Windows) for the peers you need by name.
- Configure the calling app to use an in-tunnel resolver IP directly (e.g. `dig @<resolver-ip> <name>`).

## Tunnel won't come up at all

`wg show wg-cp0` (Linux) shows the interface but no handshake, or the interface doesn't appear:

- **Endpoint unreachable.** Try `nc -uvz <endpoint-host> <endpoint-port>` from outside the tunnel — UDP probes are unreliable but the daemon's [`internal/reachability`](../internal/reachability/) prober runs the same check internally; the GUI's diagnostics pane shows the per-endpoint result.
- **Multiple endpoints in bundle, all unreachable.** Same prober ranks them and picks the first reachable one. If the bundle was minted with stale endpoints, ask the operator for a fresh one with current endpoints.
- **NAT in front of the daemon.** WireGuard tolerates NAT but the peer needs to reach you — confirm with the operator that this device is configured as the initiator (the daemon always initiates), not awaiting an inbound handshake.
- **Linux + kernel WireGuard module missing.** Current releases use userspace wireguard-go on all platforms (no kernel-module dependency), so this shouldn't bite — but if you compiled from source with a non-default tag, double-check.

## GUI launches but says "daemon unavailable"

The GUI couldn't reach the daemon over local IPC. Check the daemon is actually running ([daemon won't start](#daemon-wont-start) above), then check the IPC endpoint exists.

Packaged unit/manifest endpoints vs. binary defaults:

| Platform | Packaged service socket / pipe | `goat-client` default (`ipc.DefaultAddr()`) | `goat-clientd` default without `--socket` |
|----------|-------------------------------|---------------------------------------------|-------------------------------------------|
| Linux    | `/run/goat-client/ipc.sock` (systemd units) | `unix:///run/goat-client/ipc.sock` | `$XDG_RUNTIME_DIR/goat-clientd.sock` (or `~/.goat-client/goat-clientd.sock`, `/tmp/goat-clientd.sock`) |
| macOS    | `/var/run/goat-client/ipc.sock` (LaunchDaemon plist) | `unix:///var/run/goat-client/ipc.sock` | `$XDG_RUNTIME_DIR/goat-clientd.sock` (or `~/.goat-client/goat-clientd.sock`, `/tmp/goat-clientd.sock`) |
| Windows  | `\\.\pipe\goat-client` (`goat-client.wxs` puts `run` first, so `--ipc-pipe` is not parsed) | `\\.\pipe\goat-clientd` | `\\.\pipe\goat-clientd` |

If `goat-client` reports `permission denied` or `peer uid not authorized`:

- **Linux desktop:** confirm your user is in the `goat-client` group
  (`id` should list `goat-client`). Add with `sudo usermod -aG goat-client <user>`
  and start a fresh login session.
- **macOS:** confirm your user is in the `admin` group (or whatever group
  `--socket-group` specifies in `/Library/LaunchDaemons/io.dlf-dds.goat-clientd.plist`).
- **Linux headless / manual `goat-clientd`:** without `--socket-group`,
  `goat-clientd` binds the socket with mode `0600` (owner-only). Run
  `goat-client` via `sudo` or `sudo -u goat-client`, and pass `--daemon-addr`
  if the daemon listens on a non-default socket. See
  [README → Desktop connection on Linux and macOS](../README.md#desktop-connection-on-linux-and-macos).

## "Apple Developer ID can't be verified" / SmartScreen warning

Engineering builds carry no Apple Developer ID or Authenticode signature; cosign signs the release artifacts instead (see the README for verification).

- **macOS:** `xattr -d com.apple.quarantine /Applications/goat-client.app` clears Gatekeeper. Or right-click → Open and choose Open anyway.
- **Windows:** SmartScreen "More info → Run anyway".

These warnings will stop once the signing certs are procured and wired into `release.yml`.

## Resetting state

A reset disconnects the tunnel and deletes **all stored profiles**.
To renew one profile, [replace its bundle](quickstart.md#replace-a-bundle) instead.

Confirm the daemon's account and the full path to its bundle file
(usually `bundle.cbor`). Check the effective `--bundle` argument or the
[account default](../internal/daemon/paths.go). The [profile store](../internal/daemon/daemon.go)
uses the same directory. Stop if you cannot confirm the path or if
another daemon shares it.

### Stop the daemon

Use the stop procedure for your installation. Then confirm that no
`goat-clientd` process still uses the store. If the stop fails or you
cannot verify the result, **leave all files in place**.

| Installation | Stop and verify |
|---|---|
| Linux desktop | `sudo systemctl stop goat-clientd && systemctl show goat-clientd --property=ActiveState --value` must print `inactive`. |
| Linux headless | `sudo systemctl stop goat-clientd-headless && systemctl show goat-clientd-headless --property=ActiveState --value` must print `inactive`. |
| macOS LaunchDaemon | Run `sudo launchctl bootout system/io.dlf-dds.goat-clientd`. After it succeeds, confirm in Activity Monitor that `goat-clientd` has exited. | <!-- oss-allow: existing app identifier -->
| Windows | Stop `goat-clientd.exe` in its elevated console or through the distributor's service wrapper. Confirm in Task Manager that the process has exited. |

### Clear the store and restart

1. After you verify the stop, remove only these items from the confirmed directory, if present.
   - The bundle file
   - `active.json`
   - The `profiles` directory and all its contents

   Keep the parent directory, `trust-roots.pem` and `config.toml` intact.
2. If any removal fails, leave the daemon stopped and contact your operator.
3. Restart the same daemon.

   | Installation | Start |
   |---|---|
   | Linux desktop | `sudo systemctl start goat-clientd` |
   | Linux headless | `sudo systemctl start goat-clientd-headless` |
   | macOS LaunchDaemon | `sudo launchctl bootstrap system /Library/LaunchDaemons/io.dlf-dds.goat-clientd.plist` | <!-- oss-allow: existing app identifier -->
   | Windows | Restart the elevated process with its original arguments or use the distributor's service wrapper. |

4. Confirm the daemon responds to [a status request](cli.md#status) on its configured socket or named pipe.
5. [Import a valid bundle](quickstart.md#3-end-user-imports-the-bundle).

## Filing an issue

Open at <https://github.com/USAREUR-AF/goat-client/issues> with:

- `goat-clientd --version` output (commit hash + build flags).
- The platform + OS version.
- The relevant log excerpt — daemon log + GUI log if applicable. Redact the bundle bytes themselves; the issued-to / site / endpoint fields are fine.
- What you tried from this doc.

Vulnerabilities go to [`SECURITY.md`](../SECURITY.md), not the public issue tracker.
