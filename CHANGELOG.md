# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project uses
[Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added

- `title` and `subtitle` per server: text shown on its LAN card instead of the level name and the
  server name it reports.
- `-watch`: follow changes of the config file, for a server list that another program keeps. An empty
  list or a missing file announces none of its servers, and with `-max-age` neither does a file that
  has not been written for that long. Servers given with `-server` stay announced.

### Fixed

- A server that stops answering leaves the LAN list (after two failed refreshes, about 35 seconds)
  and returns when it answers again. Its last card used to stay until the proxy was restarted.

## [0.3.0] - 2026-12-31

### Added

- `-suffix` flag and `suffix` config key: text appended to every world name in the LAN list.

### Changed

- README: a firewall on the proxy host has to allow the random UDP port of each join, not only 7551.
- README: HTTPS on the Nintendo Switch (user report) and a separate TLS port as an alternative.

## [0.2.1] - 2026-12-12

### Changed

- Update `pion/sctp` to 1.12.2 and `pion/transport` to 5.1.6.

Only dependencies; no code of the proxy changed.

## [0.2.0] - 2026-12-12

### Added

- Support for Minecraft 26.70 (protocol 2259); older clients are served as before.
- `"https": true` per server, for servers behind a TLS proxy. Consoles since 26.70 only join such
  servers, see "Server setup" in the README.

### Fixed

- 26.70 consoles listed the worlds but could not join: they send their LAN signals in a new packet
  that has to be acknowledged.

## [0.1.0] - 2026-11-29

First version, after the pre-releases 0.1.0-rc1 and 0.1.0-rc2.

### Added

- Announces NetherNet Bedrock servers as LAN worlds (UDP 7551) with cards read live from the servers
  (`GET /v1/join`).
- Lets a console join a LAN world and sends it a Transfer packet to the real server, so it reconnects as
  a remote server with its own identity.
- Own implementation of NetherNet LAN discovery and signaling, SDP, ICE-lite (STUN), data channels
  (DCEP) and the minimal Bedrock handshake; DTLS and SCTP from `pion`.
- Configuration by JSON file or `-server host:port` flags; `-check` to verify the servers; `-v`,
  `-dump` and `-version`.
- `go install github.com/FlowLabsWorks/NetherNetProxy/cmd/nethernet-proxy@latest`; a binary built that way
  reports the module version.
- systemd unit and install script, Makefile and Docker build script.
- CI (gofmt, vet, race tests, govulncheck) and a release workflow that builds Linux and Windows
  binaries and signs them with build provenance attestations.
- Protocol watch: a scheduled workflow (`tools/protocolwatch`) compares the packet schemas Mojang
  publishes with `docs/protocol-baseline.json` every four hours and opens an issue when a packet the
  proxy depends on changes. The issue also says whether the recorded packets would change on the wire
  under the new schemas (`internal/schemacodec`).
- Community files: code of conduct, issue and pull request templates, CODEOWNERS, SUPPORT.md and a
  social preview image (`docs/assets`).
- Compatibility table in the README: which proxy version was tested with which game and server
  version on Xbox and Windows PC.

### Known limitations

- Tested on an Xbox and a Windows PC with Minecraft Bedrock 26.60 and 26.66 (protocol 2225) only,
  see the compatibility table in the README. IPv4 only.
- The replayed handshake packets are recordings of one protocol version; see `docs/UPDATING.md`.

[Unreleased]: https://github.com/FlowLabsWorks/NetherNetProxy/compare/v0.3.0...HEAD
[0.3.0]: https://github.com/FlowLabsWorks/NetherNetProxy/compare/v0.2.1...v0.3.0
[0.2.1]: https://github.com/FlowLabsWorks/NetherNetProxy/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/FlowLabsWorks/NetherNetProxy/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/FlowLabsWorks/NetherNetProxy/releases/tag/v0.1.0
