# RELEASE.2026-12-28T08-34-26Z

This is the OpenStor Migrator release RELEASE.2026-12-28T08-34-26Z. It provides
the standalone offline migration tool for converting supported MinIO Erasure XL
deployments to OpenStor OSXL 1.0.

## Highlights

- Transactional CLI commands: `check`, `convert`, `verify`, `recover`, and
  `rollback`, with source-preserving backup, durable journal, staging, and
  fingerprint revalidation.
- Strict XL2 1.3 parsing, bitrot verification, OSXL 1.0 conversion, and
  fail-closed handling of unsupported, malformed, conflicting, or unknown
  metadata.
- Conversion of buckets, objects, versioning, delete markers, Object Lock and
  event-hold state, IAM, service accounts, configuration, notifications, and
  quotas while preserving source data.
- Modern checksum metadata, multipart part checksums, completed upload identity,
  logical-parts markers, and object-lock event-hold state are validated before
  conversion and emitted only when the full state is consistent with the
  converted target layout.
- Four launch targets: `linux/amd64`, `linux/arm64`, `darwin/arm64`, and
  `windows/amd64`, plus fixed-version Linux amd64/arm64 container images.

## Compatibility and verification

OpenStor Migrator releases use immutable UTC timestamp tags
(`RELEASE.YYYY-MM-DDTHH-MM-SSZ`). The migrator is licensed under AGPL-3.0-only
and preserves the provenance and license materials in the repository. See
`docs/status.md` for the executed evidence and any outstanding verification
gates for the pinned OpenStor target packages.

## Publication

Binaries, checksums, the release manifest, and fixed-version images are built
and verified before a stable draft is published. Production release aliases are
promoted separately only after immutable image digests are verified.
