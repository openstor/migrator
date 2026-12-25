# Phase 6 status

[简体中文](zh_CN/status.md)

Current stage: repository scaffold and project identity are established; migration implementation has not started.

## Completed

- Project identity: `migrator` (repository `openstor/migrator`, module `github.com/openstor/migrator`, binary `migrator`).
- AGPL-3.0 license and provenance notices, with the one-way boundary to the Apache-2.0 OpenStor product repositories.
- Minimal buildable CLI scaffold (version and help only), basic tests, and CI.
- README, engineering guide, security policy, contribution guide, and issue/PR templates.

## Not started

- Dedicated Phase 6 architecture specification and supported source/backend/topology matrix.
- Read-only source format parsers, semantic metadata mapping, and policy/ARN/target conversion.
- Local SSE, compression, inline-data, version-history, and transition equivalence rules.
- Whole-cluster pre-flight, durable transaction journal, backup, commit, and rollback.
- Real-source end-to-end acceptance, fault injection, permissions, and authorization equivalence tests.

## Required gates

Conversion implementation must satisfy the fail-closed, source-preservation, whole-cluster transaction, semantic-equivalence, and security rules in `AGENTS.md`, and must pass real-source clone acceptance for every supported source version. Tests that were not executed are reported only as "not verified".
