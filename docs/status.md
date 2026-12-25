# Phase 6 status

[简体中文](zh_CN/status.md)

Current stage: initial Phase 6 implementation is complete for the pinned source/target matrix; real-source loop-device E2E passed locally.

## Completed

- Project identity: `migrator` (repository `openstor/migrator`, module `github.com/openstor/migrator`, binary `migrator`).
- AGPL-3.0 license, `NOTICE`, and [provenance ledger](provenance.md).
- Target-owned `github.com/openstor/openstor/pkg/migration` contract (pinned OpenStor commit `248b2f91ce9fedd505538736cbe317036293d165`).
- Strict XL2 1.3 parser, bitrot verification, OSXL 1.0 conversion, metadata/key mapping, bucket/IAM/config/notification conversion, and target system-object generation.
- Transactional CLI `check`, `convert`, `verify`, `recover`, `rollback` with source-preserving backup, durable journal, staging, fingerprint revalidation, forward recovery, and post-commit-intent rollback refusal.
- `Dockerfile.test`, loop-device runner, test driver, and `.github/workflows/e2e.yml` pinned to MinIO `7aac2a2c5b7c882e68c1ce017d8256be2feea27f` and OpenStor `248b2f91ce9fedd505538736cbe317036293d165`.
- Unit tests for metadata mapping/injection, notification/lifecycle/quota/config conversion, service-account token re-signing, XL2 strict decoding/signatures, and transaction commit/rollback/forward-recovery/fingerprint-drift behavior.

## Executed evidence

- Local Linux loop-device four-node real-source E2E: **passed** (check, convert, verify, OpenStor 4-node readback, IAM/service accounts, Webhook notification, quota, object lock, mutation, restart).
- `GOWORK=off go test ./...`, `go build ./...`, `go vet ./...`, `git diff --check`: **passed**.

## Not verified / outstanding gates

- `.github/workflows/e2e.yml` and `Dockerfile.test` image build have not been executed in GitHub Actions or Docker in this environment.
- SBOM generation and full release-artifact/license/container isolation checks are not yet automated.
- Legal/provenance release sign-off is still required before any public release or compatibility claim.

## Required gates

Conversion implementation must satisfy the fail-closed, source-preservation,
whole-cluster transaction, semantic-equivalence, and security rules in
`AGENTS.md` and the [specification](specs/2026-12-25-openstor-migrator-spec.md),
and must pass real-source loop-device E2E acceptance for every supported source
version. Tests that were not executed are reported only as "not verified".
