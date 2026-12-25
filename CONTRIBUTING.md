# Contributing to OpenStor Migrator

[Documentation index](docs/README.md) · [Security policy](SECURITY.md)

English is the canonical language for code, comments, tests, documentation, and commits. Preserve copyright headers, `LICENSE`, `NOTICE`, and historical attribution.

This repository is in initial Phase 6 scaffolding. Before adding conversion behavior, read the project [engineering guide](AGENTS.md) and wait for the dedicated migrator specification to define the supported-source matrix, metadata mapping, transaction model, and acceptance gates.

Before opening a change:

1. Build, test, vet, and format with Go `1.27.5` or newer: `go build ./...`, `go test ./...`, `go vet ./...`, and `gofmt`.
2. Run `git diff --check`.
3. Add negative tests for every rejected format, metadata state, or unsupported feature. Unsupported input must fail before the first write.
4. Preserve the AGPL-3.0 license boundary and provenance. Do not add minio-org dependencies, copy OpenStor `internal/` schemas, or mix migrator code into Apache-2.0 OpenStor repositories.
5. Update documentation and provenance notices with the implementation.

Report security issues privately through [SECURITY.md](SECURITY.md). Do not push tags, publish releases, or make release claims without explicit maintainer approval.
