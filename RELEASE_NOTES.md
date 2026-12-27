# OpenStor Migrator release notes

OpenStor Migrator releases use immutable UTC timestamp tags
(`RELEASE.YYYY-MM-DDTHH-MM-SSZ`). A release publishes platform binaries,
checksums, a release manifest, and fixed-version multi-architecture OCI images
for Linux amd64 and arm64.

## Current release line

- Standalone GNU AGPL-3.0 migration tool converting supported offline MinIO
  Erasure XL deployments to OpenStor OSXL 1.0.
- Supported source matrix, conversion behavior, rejection rules, and
  transaction semantics follow the Phase 6 specification and status in `docs/`.
- Container images are published as `ghcr.io/openstor/migrator` and, when
  configured, `openstor/migrator` on Docker Hub. Canary builds use `:canary`
  and `:sha-<short>`; release images use immutable `RELEASE.*` tags, and
  `latest` is promoted separately by digest after publication.
- Legal/provenance sign-off and the outstanding verification gates in
  `docs/status.md` remain required before any production-use claim.
