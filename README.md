<div align="center">

[![OpenStor Migrator — MinIO to OSXL 1.0 migration](./.github/openstor-migrator-banner.svg)](https://github.com/openstor/migrator)

# OpenStor Migrator

[![License](https://img.shields.io/badge/License-AGPL%203.0-blue.svg)](./LICENSE)
[![Go](https://img.shields.io/badge/Go-1.27.5-00ADD8.svg?logo=go&logoColor=white)](./go.mod)
[![Go checks](https://github.com/openstor/migrator/actions/workflows/go.yml/badge.svg)](https://github.com/openstor/migrator/actions/workflows/go.yml)
[![Release](https://github.com/openstor/migrator/actions/workflows/release.yml/badge.svg)](https://github.com/openstor/migrator/actions/workflows/release.yml)

English · [简体中文](./README_zh_CN.md)

[Documentation](./docs/README.md) · [Security](./SECURITY.md) · [Contributing](./CONTRIBUTING.md)

</div>

OpenStor Migrator is an independent, standalone migration tool for converting supported
MinIO deployments and their on-disk metadata into OpenStor's native **OSXL 1.0** format.
It is a separate repository from the Apache-2.0 [OpenStor server](https://github.com/openstor/openstor).
Its production/root module (`github.com/openstor/migrator`) shares only the public
Apache-2.0 `github.com/openstor/openstor/pkg/osxl`, `pkg/migration`,
`pkg/s3/checksum`, and `pkg/bucket/object/lock` packages. The nested test driver
module under `test/e2e/driver` has test-only MinIO/provenance dependencies, and
`Dockerfile.test` builds the pinned MinIO source for real-source E2E; neither is
a production runtime dependency of the migrator binary.

> [!IMPORTANT]
> This repository implements the initial Phase 6 supported matrix only. Read the
> [specification](./docs/specs/2026-12-25-openstor-migrator-spec.md) and run
> `migrator check` before conversion. Unsupported states fail closed. Do not use
> it on production data until the release gates listed in
> [Phase 6 status](./docs/status.md) are complete.

## Project identity

- Repository: `openstor/migrator`
- Project name: **OpenStor Migrator** (`migrator`)
- Go module: `github.com/openstor/migrator`
- Binary: `migrator`
- Target format: OSXL 1.0 through the public `github.com/openstor/openstor/pkg/osxl` package
  and the target-owned `github.com/openstor/openstor/pkg/migration` contract, with target
  metadata validated by the public `pkg/s3/checksum` and `pkg/bucket/object/lock` codecs
- License: GNU Affero General Public License v3.0 (AGPL-3.0)

## Relationship to OpenStor

The migrator is deliberately isolated from the Apache-2.0 OpenStor product family:

- The production/root `github.com/openstor/migrator` module may import only the public
  Apache-2.0 `github.com/openstor/openstor/pkg/osxl` and
  `github.com/openstor/openstor/pkg/migration` contracts and the public target metadata
  codecs `pkg/s3/checksum` and `pkg/bucket/object/lock`.
- It must not import OpenStor `internal/` packages, duplicate internal persistence schemas,
  or copy server internals.
- The nested `test/e2e/driver` module is test-only: it carries test-only
  MinIO/provenance dependencies (including MinIO Admin/Go client modules) and imports
  only public OpenStor packages for E2E inspection. `Dockerfile.test` builds the pinned
  MinIO source only to run real-source E2E. Neither is a production runtime dependency
  of the `migrator` binary.
- `openstor/openstor`, `openstor-cli`, `openstor-sdk`, and `openstor-kits` never import,
  invoke, link, or bundle migrator code.

Migration is a source-preserving, whole-cluster operation. A conversion must validate the
complete supported source topology and metadata before its first write, reject unsupported
states explicitly, and never leave a partially converted deployment silently bootable.

## Why AGPL-3.0?

The migrator exists to read and convert MinIO storage metadata and system state into
OpenStor's OSXL 1.0 format. The MinIO releases that define the newer source formats and
conversion semantics are licensed under GNU AGPLv3, and migrator conversion code may reuse
or adapt that AGPLv3-licensed code and those format definitions. Licensing the migrator
under AGPL-3.0 keeps the migration tool aligned with the copyleft obligations of that
upstream material while keeping the Apache-2.0 OpenStor server, SDK, CLI, and kits free of
AGPLv3 code.

The dependency boundary is one-way: the production/root migrator module imports only
the public Apache-2.0 `github.com/openstor/openstor/pkg/osxl`, `pkg/migration`,
`pkg/s3/checksum`, and `pkg/bucket/object/lock` packages, and OpenStor's Apache-2.0
repositories never import, invoke, or bundle migrator code. Attribution and license
materials are recorded in
[`LICENSE`](./LICENSE) and [`NOTICE`](./NOTICE). This is a project licensing decision rather
than legal advice; provenance and distribution obligations must be reviewed before a public
release claim.

## Current status

The initial supported matrix and real-source loop-device E2E harness are implemented:

- Strict XL2 1.3 parsing, OSXL 1.0 conversion through `pkg/osxl`, metadata key/table
  mapping, validated modern checksum/upload-identity/logical-parts/event-hold metadata
  handling with converted bucket Object Lock/versioning context, target logical-size
  rules, and physical part/marker coherence (MinIO internal `crc` is rejected and never
  treated as an S3 logical checksum),
  bucket/IAM/config/notification conversion, and target system-object generation through
  `pkg/migration`.
- Transactional CLI: `check`, `convert`, `verify`, `recover`, and `rollback` with
  source-preserving backup, durable journal, staged commit, fingerprint revalidation, and
  post-commit-intent rollback refusal.
- `Dockerfile.test`, loop-device runner, test driver, and `.github/workflows/e2e.yml`
  against pinned MinIO `7aac2a2c5b7c882e68c1ce017d8256be2feea27f` and OpenStor
  `af5fee1bfe6a4005809823a7ca8cc225a610ba8f` (management listener enabled via `--console-address` and
  `E2E_ADMIN_ENDPOINT`).

The four-node loop-device real-source E2E was executed locally and passed (`check`,
`convert`, `verify`, OpenStor readback, IAM/service accounts, Webhook notification,
quota, object lock, mutation, and restart). GitHub Actions loop-device E2E **passed** on previous target `8653d37ae007` ([run 53078340527](https://github.com/openstor/migrator/actions/runs/53078340527), and `Dockerfile.test` built and executed there); loop-device E2E on current target `af5fee1bfe6a` also **passed** ([run 53091057914](https://github.com/openstor/migrator/actions/runs/53091057914)); release image publish and promote workflows have **passed** ([publish](https://github.com/openstor/migrator/actions/runs/53081712722), [promote](https://github.com/openstor/migrator/actions/runs/53081983110)) for release `RELEASE.2027-01-01T03-15-48Z`; legal/provenance release
sign-off is also still required. See [Phase 6 status](./docs/status.md) and
[provenance](./docs/provenance.md).

- **Target contract pin:** the migrator module pins
  `github.com/openstor/openstor v0.0.0-20270101045006-af5fee1bfe6a` (commit
  `af5fee1bfe6a`) for the public `pkg/osxl`, `pkg/migration`, `pkg/s3/checksum`, and
  `pkg/bucket/object/lock` validation packages. This pin was generated with `go get`
  against `https://proxy.golang.org` using a fresh empty module cache and its module
  checksums verified in `go.sum`.
- **Internal library pins:** `github.com/openstor/openstor-sdk/v8` and
  `github.com/openstor/openstor-kits` are internal libraries without independent
  release tags or artifacts. The root module pins both and release manifests/evidence
  record the tested SDK and kits commits; update pins with `go get <module>@<commit-sha>`
  and verify `go.mod`/`go.sum` with `GOWORK=off` and a fresh empty `GOMODCACHE`.

## Usage

The operator guide, supported-matrix summary, safety invariants, recovery workflow, and Kubernetes examples are published at https://openstor.dev/topics/migrator/.

### Container image

The repository publishes multi-architecture (`linux/amd64`, `linux/arm64`) images to
`ghcr.io/openstor/migrator` (the only published container registry).

- `:canary` and `:sha-<short>` track builds from `main`.
- Immutable `RELEASE.YYYY-MM-DDTHH-MM-SSZ` tags are built from release tags.
- Release titles and release-note version references use the exact immutable tag; do not use SemVer or product version labels.
- `:latest` is promoted separately only by digest after a release is published and
  verified.

Use a reviewed release tag rather than `:canary` for migration work:

```sh
docker run --rm ghcr.io/openstor/migrator:<reviewed-tag> --version
```

Mount the four offline source drive roots plus the state and backup directories, and
provide secret values through environment variables. The release gates in
[Phase 6 status](./docs/status.md) still apply before any production-use claim.

### Build

Build `migrator` and prepare four offline source drive roots:

```sh
go build -o migrator .
./migrator check --source-root /mnt/src/disk1 --source-root /mnt/src/disk2 \
  --source-root /mnt/src/disk3 --source-root /mnt/src/disk4 \
  --master-key-file /secure/master.key --target-root-credentials-file /secure/target.creds
./migrator convert --source-root /mnt/src/disk1 --source-root /mnt/src/disk2 \
  --source-root /mnt/src/disk3 --source-root /mnt/src/disk4 \
  --state-dir /secure/migrator-state --backup-dir /secure/migrator-backup \
  --master-key-file /secure/master.key --target-root-credentials-file /secure/target.creds
./migrator verify --state-dir /secure/migrator-state
./migrator recover --state-dir /secure/migrator-state [--commit]
./migrator rollback --state-dir /secure/migrator-state
```

Secret files must be regular non-symlink files with no group/other permissions (mode
`0600`). Environment alternatives are `OPENSTOR_MIGRATOR_MASTER_KEY`,
`OPENSTOR_MIGRATOR_SOURCE_CREDENTIALS`, and
`OPENSTOR_MIGRATOR_TARGET_ROOT_CREDENTIALS`. `rollback` is refused after
`COMMIT_INTENT`; `recover --commit` rolls a fully staged transaction forward.

## Repository layout

- `main.go`, `cmd/` — CLI entry point and secret-file handling.
- `internal/source/xl2/` — strict pinned XL2 1.3 parser and bitrot verification.
- `internal/convert/` — fail-closed metadata/object/system-document conversion.
- `internal/transaction/` — backup, journal, staging, commit, recovery, and rollback.
- `test/e2e/` — driver, pinned source manifest, and loop-device E2E runner.
- `Dockerfile.test`, `.github/workflows/e2e.yml` — build-from-source real-source E2E.
- `Dockerfile`, `Dockerfile.ci`, `.github/workflows/{docker,release,publish-release,promote-release,release-checks}.yml` — source and CI container images, immutable release staging, publication, and digest promotion.
- `scripts/` — repository boundary checks and release/image verification helpers.
- `docs/` — specification, status, and provenance ledger.
- `LICENSE`, `NOTICE` — AGPL-3.0 license and provenance notices.

## Development

Use Go 1.27.5 or newer:

```sh
go build ./...
go test ./...
go vet ./...
make check
```

`make check` includes the Go test/vet/boundary gates and the offline release/image
tooling tests (`scripts/test_release_*.py`).

Run `migrator --version` after `go build -o migrator .`.

Report suspected vulnerabilities privately through [SECURITY.md](./SECURITY.md). Read
[CONTRIBUTING.md](./CONTRIBUTING.md) before opening a change.

## License and provenance

OpenStor Migrator is licensed under the [GNU Affero General Public License v3.0](./LICENSE).
See [`NOTICE`](./NOTICE) and [`docs/provenance.md`](./docs/provenance.md) for the license
rationale, upstream MinIO AGPLv3 provenance, and the Apache-2.0 notices for the public
`pkg/osxl`, `pkg/migration`, `pkg/s3/checksum`, and `pkg/bucket/object/lock` packages it
consumes.

OpenStor Migrator is an independent project and is not affiliated with, endorsed by, or
sponsored by MinIO or any upstream project.
