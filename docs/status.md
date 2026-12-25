# Phase 6 status

[简体中文](zh_CN/status.md)

Current stage: the Phase 6 specification is complete; conversion implementation has not started.

## Completed

- Project identity: `migrator` (repository `openstor/migrator`, module `github.com/openstor/migrator`, binary `migrator`).
- AGPL-3.0 license and provenance notices, with the one-way boundary to the Apache-2.0 OpenStor product repositories.
- Minimal buildable CLI scaffold (version and help only), basic tests, and CI.
- README, engineering guide, security policy, contribution guide, and issue/PR templates.
- [Phase 6 normative specification](specs/2026-12-25-openstor-migrator-spec.md), including:
  - initial pinned MinIO `main` four-node/one-loop-device-per-node source matrix;
  - strict XL2 1.3 → OSXL 1.0 semantic metadata conversion and rejection rules;
  - target-owned `pkg/migration` system-document/system-object contract;
  - source-preserving backup, durable journal, forward recovery, and rollback boundaries;
  - mandatory `Dockerfile.test` real-source E2E using loop devices and OpenStor readback;
  - GitHub Actions `ubuntu-latest` resource limits and cleanup design;
  - AGPL/Apache-2.0 provenance and release-isolation gates.

## Not started

- Target-owned `github.com/openstor/openstor/pkg/migration` implementation.
- Source XL2 1.3 parser, OSXL converter, metadata/key mapping, and system metadata conversion.
- Transactional CLI (`check`, `convert`, `verify`, `recover`, `rollback`).
- `Dockerfile.test`, loop-device cluster harness, test driver, and real-source E2E workflow.
- Fault-injection, negative matrix, SBOM/provenance verification, and legal/provenance sign-off.

## Required gates

Conversion implementation must satisfy the fail-closed, source-preservation,
whole-cluster transaction, semantic-equivalence, and security rules in
`AGENTS.md` and the [specification](specs/2026-12-25-openstor-migrator-spec.md),
and must pass real-source loop-device E2E acceptance for every supported source
version. Tests that were not executed are reported only as "not verified".
