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

On Linux, check the unit for the package you installed.

| Package | Check the service |
|---|---|
| Desktop DEB or RPM | `systemctl is-active goat-clientd` |
| Headless DEB or RPM | `systemctl is-active goat-clientd-headless` |

The headless RPM unit has the same unsupported flags and `Type=notify`
setting as the desktop units. Get a compatible unit from your distributor.
The headless DEB uses `Type=simple`. Continue only after the service starts
and the operator confirms the trust file and bundle path.

## 3. End-user imports the bundle

Two paths — pick whichever your end-user prefers.

### 3a. GUI bundle import (default)

Launch the goat-client app from your application menu / Start Menu / `/Applications`. The window opens to the bundle-import dialog. Either:

- **Drag and drop** `alice-bundle.cbor` onto the dialog, or
- Click **Choose file…** and navigate to it, or
- **Double-click `alice-bundle.cbor`** in your file manager — on platforms where the package registers the `.cbor` MIME type, this opens the GUI and pre-fills the dialog.

The dialog parses the CBOR locally (no network) and renders:

- Issued to (e.g. `alice@example.com`)
- Site (e.g. `site-prod-1`)
- Not before / not after (validity window)
- Peer pubkey (Curve25519, base64)
- Endpoint list (`host:port` per endpoint)

Click **Apply**. The GUI hands the parsed bundle to the daemon over local IPC; the daemon verifies the ECDSA P-256 signature against the pinned offline-CA root, persists the bundle to the platform-specific bundle directory (mode 0600), and brings up the wg-cp0 tunnel. The system tray icon goes amber → green when handshake completes.

### 3b. Manual drop (headless / scripted)

If there's no GUI on the box, drop the bundle at the platform path and restart the daemon. The daemon reads it on startup, verifies, and brings up the tunnel.

| Platform | Bundle path                                              | Restart command                                              |
|----------|----------------------------------------------------------|--------------------------------------------------------------|
| Linux desktop| `/var/lib/goat-client/bundle.cbor`                       | `sudo systemctl restart goat-clientd`                        |
| Linux headless| `/var/lib/goat-client/bundle.cbor`                       | `sudo systemctl restart goat-clientd-headless`                        |
| macOS    | `/Library/Application Support/goat-client/bundle.cbor`   | `sudo launchctl kickstart -k system/io.dlf-dds.goat-clientd` | <!-- oss-allow: existing app identifier -->
| Windows  | `%ProgramData%\goat-client\bundle.cbor`                  | `Restart-Service goat-clientd`                               |

For Linux, first confirm the unit runs as `goat-client` and uses
`--bundle=/var/lib/goat-client/bundle.cbor`. If the user or path differs,
ask the operator for the matching settings. Keep the bundle readable only
by the service account.

```bash
sudo install -o goat-client -g goat-client -m 0600 alice-bundle.cbor /var/lib/goat-client/bundle.cbor
```

After the copy succeeds, run only the commands for your package. Press
Ctrl-C to stop following the log.

| Linux package | Restart and follow the log |
|---|---|
| Desktop | `sudo systemctl restart goat-clientd && sudo journalctl -u goat-clientd -f` |
| Headless | `sudo systemctl restart goat-clientd-headless && sudo journalctl -u goat-clientd-headless -f` |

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
