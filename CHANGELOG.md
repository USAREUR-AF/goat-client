# Changelog

All notable changes to goat-client are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html)
with the `goat-client-` tag prefix described in [`CONTRIBUTING.md`](CONTRIBUTING.md#releases).

## [Unreleased]

First public release of goat-client.

- Cross-platform daemon (`goat-clientd`) and Fyne GUI / CLI (`goat-client`)
  for Linux, macOS and Windows, plus iOS and Android shells.
- Three operating modes on every platform: `wg-cp0-only`, `netbird-only`
  and `combined`, chosen at install and switchable at runtime.
- The inner mesh embeds the NetBird client from
  [USAREUR-AF/netbird](https://github.com/USAREUR-AF/netbird).
- A public build trusts the system roots only and pins no enrollment-bundle
  signing key. Deployments add their private CA root in
  `internal/ipc/grpc/trust/` and their signing keys in
  `internal/trustanchor/anchors.yaml` before building.
- The inner mesh keeps its NetBird config, and with it the device's WireGuard
  key, in `<user config dir>/goat-client/netbird/<management>/`, so a restart
  stays the same peer instead of registering a new one. One directory per
  management URL. The NetBird client writes its last network map there and,
  when management is unreachable at start, comes up from it (USAREUR-AF/goatcore
  ADR 1273).
- The embedded NetBird client is the fork's sync of NetBird v0.85.0, which
  carries NetBird's hybrid X25519 + ML-KEM-1024 pre-shared key. An enrollment
  bundle's `inner_mesh_setup` may set `pq_mlkem_enabled` and `pq_mlkem_strict`
  (USAREUR-AF/goatcore ADR 1303); the client turns ML-KEM on, or on and strict,
  to match. The management account floor applies as well, and the client runs
  the stricter of the two. Older clients do not decode these fields, so a
  bundle that sets them fails their signature check.
