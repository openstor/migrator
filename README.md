<div align="center">

[![OpenStor Migrator — MinIO to OSXL 1.0 migration](./.github/openstor-migrator-banner.svg)](https://github.com/openstor/migrator)

# OpenStor Migrator

[![License](https://img.shields.io/badge/License-AGPL%203.0-blue.svg)](./LICENSE)
[![Go](https://img.shields.io/badge/Go-1.27.5-00ADD8.svg?logo=go&logoColor=white)](./go.mod)
[![Go checks](https://github.com/openstor/migrator/actions/workflows/go.yml/badge.svg)](https://github.com/openstor/migrator/actions/workflows/go.yml)

English · [简体中文](./README_zh_CN.md)

[Documentation](./docs/README.md) · [Security](./SECURITY.md) · [Contributing](./CONTRIBUTING.md)

</div>

OpenStor Migrator is an independent, standalone migration tool for converting supported
MinIO deployments and their on-disk metadata into OpenStor's native **OSXL 1.0** format.
It is a separate repository from the Apache-2.0 [OpenStor server](https://github.com/openstor/openstor)
and shares only the public `github.com/openstor/openstor/pkg/osxl` format package.

> [!IMPORTANT]
> This repository is in its initial Phase 6 scaffold. Conversion commands are not
> implemented yet. Do not use it against production data.

## Project identity

- Repository: `openstor/migrator`
- Project name: **OpenStor Migrator** (`migrator`)
- Go module: `github.com/openstor/migrator`
- Binary: `migrator`
- Target format: OSXL 1.0 through the public `github.com/openstor/openstor/pkg/osxl` package
- License: GNU Affero General Public License v3.0 (AGPL-3.0)

## Relationship to OpenStor

The migrator is deliberately isolated from the Apache-2.0 OpenStor product family:

- `openstor/migrator` may import the public Apache-2.0 `github.com/openstor/openstor/pkg/osxl`
  package and other explicitly approved public contracts.
- It must not import OpenStor `internal/` packages, duplicate internal persistence schemas,
  or copy server internals.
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

The dependency boundary is one-way: the migrator imports only the public Apache-2.0
`github.com/openstor/openstor/pkg/osxl` package, and OpenStor's Apache-2.0 repositories never
import, invoke, or bundle migrator code. Attribution and license materials are recorded in
[`LICENSE`](./LICENSE) and [`NOTICE`](./NOTICE). This is a project licensing decision rather
than legal advice; provenance and distribution obligations must be reviewed before a public
release claim.

## Current status

Phase 6 has started with repository setup and project identity. The
[Phase 6 specification](./docs/specs/2026-12-25-openstor-migrator-spec.md) defines the
supported source matrix, semantic conversion, transaction/rollback model, and mandatory
real-source loop-device end-to-end test; the conversion engine and test harness are not
implemented yet. See [Phase 6 status](./docs/status.md) for the current boundary and
the required gates.

## Repository layout

- `main.go` and `cmd/` — CLI entry point; currently provides version and help scaffolding.
- `docs/` — project status, architecture, and migration specifications.
- `.github/` — workflow, issue templates, and project banner.
- `LICENSE`, `NOTICE` — AGPL-3.0 license and provenance notices.
- `go.mod` — Go 1.27.5 module definition.

## Development

Use Go 1.27.5 or newer:

```sh
go build ./...
go test ./...
go vet ./...
```

Run `migrator --version` after `go build -o migrator .`.

Report suspected vulnerabilities privately through [SECURITY.md](./SECURITY.md). Read
[CONTRIBUTING.md](./CONTRIBUTING.md) before opening a change.

## License and provenance

OpenStor Migrator is licensed under the [GNU Affero General Public License v3.0](./LICENSE).
See [`NOTICE`](./NOTICE) for the license rationale, upstream MinIO AGPLv3 provenance, and
the Apache-2.0 notice for the public OSXL package it consumes.

OpenStor Migrator is an independent project and is not affiliated with, endorsed by, or
sponsored by MinIO or any upstream project.
