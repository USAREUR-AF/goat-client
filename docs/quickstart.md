# goat-client quickstart

End-to-end walk: operator mints a bundle, end-user installs goat-client and imports it, then verifies the wg-cp0 tunnel is up.

## Roles

- **Operator** — has the offline-CA root + the wg-cp0 site config. Mints one bundle per device using `bundle-create` from [goatcore](https://github.com/USAREUR-AF/goatcore/tree/main/ops/enrollment/cmd/bundle-create).
- **End-user** — receives the bundle, installs goat-client on their laptop / desktop, and imports the bundle. On a desktop with the GUI, no CLI is needed past the install command. On a headless box (no GUI), import + drive the tunnel from the shell — see [`docs/cli.md`](cli.md).

## 1. Operator mints the bundle

Bundle creation lives in goatcore under [`ops/enrollment/cmd/bundle-create`](https://github.com/USAREUR-AF/goatcore/tree/main/ops/enrollment/cmd/bundle-create). Operator runs (against the offline CA, on a clean operator machine):

```bash
cd goatcore   # a clone of github.com/USAREUR-AF/goatcore
go run ./ops/enrollment/cmd/bundle-create \
  --ca-key   /path/to/offline-ca/signing.key \
  --ca-cert  /path/to/offline-ca/ca.pem \
  --issued-to "alice@example.com" \
  --site      "site-prod-1" \
  --not-after "2026-08-10T00:00:00Z" \
  --endpoint  "203.0.113.42:51820" \
  --peer-pubkey-out alice.peer.pub \
  --out alice-bundle.cbor
```

The CBOR bundle (~1.5 kB) carries the issued-to / site / validity window / peer Curve25519 pubkey / endpoint list and is ECDSA P-256-signed by the offline CA. Hand `alice-bundle.cbor` to the end-user via your normal out-of-band channel — encrypted email, file drop, USB, or QR scan via [`docs/qr-bundle.md`](qr-bundle.md) for an air-gapped device.

The bundle is single-use-by-policy but technically reusable until `not-after`; rotate by minting a new one before the old one expires.

## 2. End-user installs goat-client

Get the package from your operator. Confirm the [trust file and startup
arguments](../README.md#desktop-enrollment-trust) before you import a bundle.
For desktop packages, follow the [install instructions](../README.md#install).

For the headless RPM, the bundled unit passes unsupported flags and
uses `Type=notify`. Before checking the service, have the administrator
install a compatible unit from the distributor as
`/etc/systemd/system/goat-clientd-headless.service`. Preserve local
settings. Check the unit and overrides against the approved configuration,
then run the following commands.

```bash
sudo systemctl daemon-reload &&
sudo systemctl restart goat-clientd-headless &&
systemctl is-active goat-clientd-headless
```

On Linux, check the unit for the package you installed.

| Package | Check the service |
|---|---|
| Desktop DEB or RPM | `systemctl is-active goat-clientd` |
| Headless DEB or RPM | `systemctl is-active goat-clientd-headless` |

The headless DEB uses `Type=simple`. For every package, stop if startup
fails or the operator cannot confirm the trust file and bundle path.

## 3. End-user imports the bundle

For first enrollment, use the desktop app or the manual steps below.
If a profile already exists, see [Replace a bundle](#replace-a-bundle).

### 3a. GUI bundle import (default)

On Linux and macOS, check the [desktop connection](../README.md#desktop-connection-on-linux-and-macos)
before importing or replacing a bundle. The app needs the daemon's socket
and account. If the packaged service uses a different account from the
desktop session, ask the operator to handle the import. Keep the socket
permissions unchanged.

Open **Bundle** in the desktop app. Drag the file onto the window or
click **Choose bundle file...**. Check the device, site, validity dates
and peer key against the operator's information. If they match, click
**Apply**. The app sends the bundle to the running daemon for verification
and storage. Stop if the import fails. After a successful import, click
**Connect** if disconnected and check **Status** for a recent handshake.

### 3b. Manual drop (headless / scripted)

Use this method only when the profile store is empty. Have the operator
verify the signed bundle, intended device and validity period before
copying it. Legacy migration can activate an expired bundle. If the
operator cannot confirm that the bundle is current, stop and request
a fresh bundle.

Confirm the daemon's configured path and service account first. On startup, a successful
migration creates and activates the `default` profile and leaves the
original file in place. The daemon skips migration if any profile exists.

| Platform | Bundle path                                              | Restart command                                              |
|----------|----------------------------------------------------------|--------------------------------------------------------------|
| Linux desktop| `/var/lib/goat-client/bundle.cbor`                       | `sudo systemctl restart goat-clientd`                        |
| Linux headless| `/var/lib/goat-client/bundle.cbor`                       | `sudo systemctl restart goat-clientd-headless`                        |
| macOS    | `/Library/Application Support/goat-client/bundle.cbor`   | `sudo launchctl kickstart -k system/io.dlf-dds.goat-clientd` | <!-- oss-allow: existing app identifier -->
| Windows  | `%ProgramData%\goat-client\bundle.cbor`                  | Restart the `goat-clientd.exe` process (or the distributor's service wrapper) |

For Linux, first confirm the unit runs as `goat-client` and uses
`--bundle=/var/lib/goat-client/bundle.cbor`. If the user or path differs,
ask the operator for the matching settings. Keep the bundle readable only
by the service account. On Windows, confirm the service passes
`--bundle=%ProgramData%\goat-client\bundle.cbor` before any positional
argument; without a parsed `--bundle` flag, the daemon falls back to
`%APPDATA%\goat-client\bundle.cbor` under the service account.

```bash
sudo install -o goat-client -g goat-client -m 0600 alice-bundle.cbor /var/lib/goat-client/bundle.cbor
```

After the copy succeeds, run only the commands for your package. Press
Ctrl-C to stop following the log.

| Linux package | Restart and follow the log |
|---|---|
| Desktop | `sudo systemctl restart goat-clientd && sudo journalctl -u goat-clientd -f` |
| Headless | `sudo systemctl restart goat-clientd-headless && sudo journalctl -u goat-clientd-headless -f` |

### Replace a bundle

Copying a new file over `bundle.cbor` and restarting leaves the old
profile in use. The one-shot `--import-bundle` command also runs before
the daemon loads the active profile.

1. On Linux and macOS, check the account and socket in section 3a. In the desktop app, open **Profiles**. Confirm the intended profile
   is active. Before switching to an inactive profile, confirm that its
   existing bundle is still valid — switching can attempt to connect
   before you import the replacement. If the existing bundle has expired
   or you cannot confirm its validity, leave the profile inactive and
   contact your operator. Otherwise, select the profile, click **Switch
   to selected**, and confirm the active marker before continuing.
2. Disconnect the tunnel. Open **Bundle** and choose the replacement.
   Verify its details and click **Apply**. The running daemon replaces
   the active profile's bundle after validation.
3. Check the site and expiration date after the import. Reconnect and
   check for a recent handshake. Stop if the import fails or the details
   differ from what the operator issued.

On headless Linux, have the operator run a compatible local client as
the daemon's service account (`goat-client` in the packaged units).
Use the running daemon's configured socket. The headless DEB sets
`/run/goat-client/ipc.sock`. Check the replacement unit for the RPM.
The packaged daemon checks the client's user ID for changes, including
`importBundle`. Access to the socket alone is insufficient.

Confirm the active profile, disconnect, send the replacement through
`importBundle`, verify the reply and reconnect. If no compatible client
is available, contact the distributor. Keep the existing profiles intact.

## 4. Verify the tunnel is up

Run the platform-native WireGuard inspector. You're looking for **a recent handshake** (seconds, not hours) on `wg-cp0` and traffic to the configured endpoint.

### Linux

```bash
sudo wg show wg-cp0
# interface: wg-cp0
#   public key:  <your-device-pubkey>
#   listening port: <ephemeral>
# peer: <peer-pubkey-from-bundle>
#   endpoint: 203.0.113.42:51820
#   latest handshake: 12 seconds ago
#   transfer: 184 B received, 256 B sent
```

If you don't see `wg-cp0`, the daemon isn't up — see [troubleshooting.md](troubleshooting.md#daemon-wont-start).

### macOS

There's no native `wg show`; goat-client uses wireguard-go and creates a `utun*` interface. Check it via `ifconfig`:

```bash
ifconfig | awk '/^utun/{u=$1} /inet6.*fe80/{print u}'   # list utun* interfaces
ifconfig utun5                                            # whichever one your daemon owns
```

The daemon also exposes status over the local IPC socket — the GUI's diagnostics pane shows handshake age, peer pubkey, and bytes-in/out (same data, friendlier display).

### Windows

```powershell
Get-NetAdapter -Name wg-cp0
# Name      InterfaceDescription   Status   MacAddress           LinkSpeed
# ----      --------------------   ------   ----------           ---------
# wg-cp0    Wintun Userspace Tu... Up       00-00-00-00-00-00    100 Gbps
```

Or run the GUI's diagnostics pane for handshake details.

## 5. (Optional) Confirm reachability

Once the tunnel is up, ping a known peer behind it:

```bash
ping -c 3 <peer-internal-ip>
```

If the tunnel handshakes but ping fails, the most likely culprit is DNS resolution inside the tunnel. The per-platform DNS adapters (systemd-resolved / scutil / NRPT) ship live in v0.1.1, but if your bundle doesn't carry resolvers — or if you're stuck on a v0.1.0 install — ping by IP and configure your apps to resolve via a host file or external resolver. See [troubleshooting.md](troubleshooting.md#tunnel-up-but-dns-broken).

## Where to next

- [`cli.md`](cli.md) — drive + inspect the daemon from a shell (`goat-client status / connect / disconnect / getmode / setmode`); the load-bearing path for headless boxes and ops scripts.
- [`troubleshooting.md`](troubleshooting.md) — when something doesn't come up.
- [`qr-bundle.md`](qr-bundle.md) — QR-encoded bundles for air-gapped or mobile delivery.
- [README → Verifying release artifacts](../README.md#verifying-release-artifacts) — verify the signature on a published desktop archive.
