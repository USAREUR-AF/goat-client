# goat-client quickstart

End-to-end walk: operator mints a bundle, end-user installs goat-client and imports it, then verifies the wg-cp0 tunnel is up.

## Roles

- **Operator** — has the offline-CA root + the wg-cp0 site config. Mints one bundle per device using `bundle-create` from [goatcore](https://github.com/USAREUR-AF/goatcore/tree/main/ops/enrollment/cmd/bundle-create).
- **End-user** — receives the bundle, installs goat-client on their laptop / desktop, and imports the bundle. On a desktop with the GUI, no CLI is needed past the install command. On a headless box (no GUI), import + drive the tunnel from the shell — see [`docs/cli.md`](cli.md).

## 1. Operator mints the bundle

Follow the operator steps in goatcore's [new peer onboarding procedure](https://github.com/USAREUR-AF/goatcore/blob/main/docs/design/wg-cp0-peer-lifecycle.md#a-new-peer-onboarding).
Use your site's approved signing mode. The example uses a development CA.
For the current options, run `go run ./cmd/bundle-create --help` from
[`ops/enrollment`](https://github.com/USAREUR-AF/goatcore/tree/main/ops/enrollment) in the goatcore checkout.

Issue one signed bundle per device. The bundle contains the device's
private key. Deliver it to the intended user through an approved secure
channel. For an offline device, see [QR delivery](qr-bundle.md).
The examples below use `alice-bundle.cbor` as the filename.

Use the bundle once. It remains reusable until it expires. Issue a
replacement before expiry.

## 2. End-user installs goat-client

Get the package from your operator. Install the verified
[trust file](../README.md#desktop-enrollment-trust) before starting the
service, then follow the [install instructions](../README.md#install).

On Linux, check the unit for the package you installed.

| Package | Check the service |
|---|---|
| Desktop DEB or RPM | `systemctl is-active goat-clientd` |
| Headless DEB or RPM | `systemctl is-active goat-clientd-headless` |

On Linux desktop installs, add each authorized desktop user to the
`goat-client` group (`sudo usermod -aG goat-client <user>`) and start a
new login session so the GUI can reach `/run/goat-client/ipc.sock`.
For every package, stop if startup fails or the operator cannot confirm
the trust file and bundle path.

## 3. End-user imports the bundle

For first enrollment, use the desktop app or the manual steps below.
If a profile already exists, see [Replace a bundle](#replace-a-bundle).

### 3a. GUI bundle import (default)

On Linux and macOS, confirm your account is authorized for the daemon's
IPC socket (`goat-client` group on Linux desktop, `admin` group on macOS;
see [desktop connection](../README.md#desktop-connection-on-linux-and-macos)).

Open **Bundle** in the desktop app. Drag the file onto the window or
click **Choose bundle file...**. Check the device, site, validity dates
and peer key against the operator's information. If they match, click
**Apply**. The app sends the bundle to the running daemon for verification
and storage. Stop if the import fails. After a successful import, click
**Connect** if disconnected and check **Status** for a recent handshake.

### 3b. Manual drop (headless / scripted)

Use this method only when the profile store is empty. Have the operator
verify the signed bundle, intended device and validity period before
copying it — the daemon rejects expired bundles during legacy migration.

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

1. In the desktop app, open **Profiles**.
   - **To renew an inactive (or expired) profile before activating it:**
     select the profile and click **Replace bundle…**, then choose the new
     bundle file. The daemon validates and replaces that profile's bundle
     in place without activating or connecting it (switching to an expired
     profile is rejected by the daemon). Confirm the updated expiration
     date in the profile list, then click **Switch to selected** when you
     are ready to connect.
   - **To renew the currently active profile:** disconnect the tunnel,
     then either click **Replace bundle…** on **Profiles** or open
     **Bundle**, choose the replacement file, verify its details and click
     **Apply**.
2. Check the site and expiration date after the import. Reconnect (or
   switch to the renewed profile) and check **Status** for a recent
   handshake. Stop if the import fails or the details differ from what
   the operator issued.

On headless Linux, have the operator run a compatible local client as
`root` (`sudo`) or as the daemon's service account (`goat-client`) against
`/run/goat-client/ipc.sock`. The packaged headless daemon keeps the socket
at mode `0600` (owner-only) and verifies peer credentials on every
mutating IPC call, including `importBundle` and `addProfile`.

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
