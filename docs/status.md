# Phase 6 status

[简体中文](zh_CN/status.md)

Current stage: initial Phase 6 implementation is complete for the pinned source/target matrix; real-source loop-device E2E passed locally.

## Completed

- Project identity: `migrator` (repository `openstor/migrator`, module `github.com/openstor/migrator`, binary `migrator`).
- AGPL-3.0 license, `NOTICE`, and [provenance ledger](provenance.md).
- Target-owned public Apache-2.0 OpenStor packages pinned to `github.com/openstor/openstor v0.0.0-20270101045006-af5fee1bfe6a` (commit `af5fee1bfe6a`) for validation: `pkg/osxl`, `pkg/migration`, `pkg/s3/checksum`, and `pkg/bucket/object/lock`. `migration.TargetFormatVersion` remains `1`. Refreshed via `go get` against `https://proxy.golang.org` with a fresh empty module cache; `go.sum` checksums verified.
- Package boundary: the production/root `github.com/openstor/migrator` module imports only those four public packages. The nested `test/e2e/driver` module is test-only with test-only MinIO/provenance dependencies, and `Dockerfile.test` builds pinned MinIO source for E2E; neither is a production runtime dependency of the `migrator` binary.
- Strict XL2 1.3 parser, bitrot verification, OSXL 1.0 conversion, metadata/key mapping, bucket/IAM/config/notification conversion, and target system-object generation.
- Validated modern object-state mapping for completed objects: checksum metadata, multipart part checksums, completed upload identity, logical-parts marker, and Object Lock event-hold state. Each row is preserved byte-for-byte only when the full state is valid and consistent with the object version/bucket/object, converted bucket Object Lock/versioning context, target logical-size rules (compressed actual-size, encrypted decrypted size, legacy plaintext fallback), and converted physical part/marker layout under the target public codecs; malformed, partial, conflicting, unknown, or delete-marker forms fail closed. MinIO internal `crc` is rejected and never converted to an S3 logical checksum; active multipart and OpenStor-prefixed source keys remain fail closed.
- Transactional CLI `check`, `convert`, `verify`, `recover`, `rollback` with source-preserving backup, durable journal, staging, fingerprint revalidation, forward recovery, and post-commit-intent rollback refusal.
- `Dockerfile.test`, loop-device runner, test driver, and `.github/workflows/e2e.yml` pinned to MinIO `7aac2a2c5b7c882e68c1ce017d8256be2feea27f` and the current OpenStor E2E commit `af5fee1bfe6adb17b37779b2c34ffd51d1a6096b` (also pinned in `test/e2e/sources.json` and `test/e2e/run-e2e.sh` `target_commit`).
- Container image and timestamp release workflows following the OpenStor project scheme: `Dockerfile`, `Dockerfile.ci`, canary `.github/workflows/docker.yml`, immutable release image staging in `.github/workflows/release.yml`, manual `.github/workflows/publish-release.yml`, digest-based `.github/workflows/promote-release.yml`, and offline `.github/workflows/release-checks.yml` coverage for release/image helper scripts. Release manifests and evidence record the tested `openstor-sdk` and `openstor-kits` commits; both are internal libraries without independent release tags or artifacts.
- Unit tests for metadata mapping/injection, modern checksum/upload-identity/logical-parts/event-hold validation and round-trip conversion, notification/lifecycle/quota/config conversion, service-account token re-signing, XL2 strict decoding/signatures, and transaction commit/rollback/forward-recovery/fingerprint-drift behavior.

## Executed evidence

- Local Linux loop-device four-node real-source E2E: **passed historically** on the initial `5de4f9c738e9aeebd5cf670776e6bcaf2d8a855c` target (check, convert, verify, OpenStor 4-node readback, IAM/service accounts, Webhook notification, quota, object lock, mutation, restart). This run predates the modern object-state mappings and the refreshed `8653d37ae007` target module pin; it is not evidence for those rows.
- `GOWORK=off go test ./... -count=1`, focused `GOWORK=off go test -race ./internal/convert -count=1`, `go build ./...`, `go vet ./...`, `bash scripts/check-boundary.sh`, and `git diff --check`: **passed** (see SDD task-18 logs for the recorded run).

## Not verified / outstanding gates

- Real-source MinIO E2E has not been rerun against the modern target pin or with source objects carrying `x-minio-internal-crc` or exact versioned modern state/event-hold metadata keys. Those mappings and rejections are covered by synthetic conversion fixtures and target public-codec tests only; real-source scenarios remain not verified.
- Target `go.mod` pin refresh (`v0.0.0-20270101045006-af5fee1bfe6a`) and public Go module proxy availability with a fresh module cache: **verified**.
- Target pin locations (`go.mod`, `Dockerfile.test` `OPENSTOR_REF`, `test/e2e/sources.json` `target.commit`, `run-e2e.sh` `target_commit`, `.github/workflows/e2e.yml` default `OPENSTOR_REF`) are all refreshed to `af5fee1bfe6adb17b37779b2c34ffd51d1a6096b`.
- GitHub Actions `.github/workflows/e2e.yml` loop-device E2E on the refreshed target: **verified PASS** in CI run [run 53078340527](https://github.com/openstor/migrator/actions/runs/53078340527) (migrator commit `c937ce563c39dd0cd8f2fb162b7bcd17a1999835`, target commit `8653d37ae007db17b37779b2c34ffd51d1a6096b`), which also built the `Dockerfile.test` image in GitHub Actions. Management-listener wiring (`--console-address` and `E2E_ADMIN_ENDPOINT`/`adminHost`) executed in that run. Local non-root loop-device execution was not run in this environment; the GitHub Actions run is the executed evidence.
- Current target OpenStor `af5fee1bfe6a4005809823a7ca8cc225a610ba8f` (`v0.0.0-20270101045006-af5fee1bfe6a`, startup subsystem nil-guard fix): module pin refreshed via `go get` on `https://proxy.golang.org` with a fresh empty `GOMODCACHE` and verified with `-mod=readonly` (**verified locally**). Local non-root loop-device execution was **not run** in the local shell (**not verified** locally); GitHub Actions `.github/workflows/e2e.yml` loop-device E2E on this target **passed** (**verified in CI**) in run [run 53091057914](https://github.com/openstor/migrator/actions/runs/53091057914) (migrator commit `3ac17664126e07135c52b133458c8411aa845fc7`, target commit `af5fee1bfe6a4005809823a7ca8cc225a610ba8f`), alongside `go.yml` (`53091057876`), `release-checks.yml` (`53091057928`) and server `Four-node S3 E2E` on `af5fee1` (`53090690663`). Historical run `53078340527` above tested previous target `8653d37ae007`.
- Image build, canary, draft release, publish and promote workflows **passed in GitHub Actions** for release `RELEASE.2027-01-01T03-15-48Z` ([publish](https://github.com/openstor/migrator/actions/runs/53081712722), [promote](https://github.com/openstor/migrator/actions/runs/53081983110), GHCR `ghcr.io/openstor/migrator:RELEASE.2027-01-01T03-15-48Z` digest matches `release-manifest.json` and `:latest`). `Dockerfile.ci` build, release and publish/promote were executed remotely in GitHub Actions, not on this local host; the release/image helper scripts and configuration invariants were verified offline with `python3 -m unittest discover -s scripts -p 'test_release_*.py' -v`.
- SBOM generation and full release-artifact/license/container isolation checks are not yet automated.
- Legal/provenance release sign-off is still required before any public release or compatibility claim.

## Required gates

Conversion implementation must satisfy the fail-closed, source-preservation,
whole-cluster transaction, semantic-equivalence, and security rules in
`AGENTS.md` and the [specification](specs/2026-12-25-openstor-migrator-spec.md),
and must pass real-source loop-device E2E acceptance for every supported source
version. Tests that were not executed are reported only as "not verified".
