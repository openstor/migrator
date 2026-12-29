# OpenStor Migrator Engineering Guide

This file governs `openstor/migrator` and provides durable rules for future contributors.

## 1. Language and documentation

English is canonical for AGENTS files, architecture, design documents, implementation plans, code comments, identifiers, test names, commit messages, and normative documentation. Localized README files are optional reading aids only. Preserve historical documents in their original language.

## 2. Repository responsibility and boundary

`openstor/migrator` is the standalone GNU AGPLv3 migration tool for converting supported MinIO deployments to OpenStor OSXL 1.0.

- Module: `github.com/openstor/migrator`
- Binary: `migrator`
- Target format: OSXL 1.0 through public `github.com/openstor/openstor/pkg/osxl`
- Dependency direction: migrator may import only approved public Apache-2.0 OpenStor packages. Never import OpenStor `internal/` packages or duplicate internal config, IAM, bucket, or notification persistence schemas.
- OpenStor's Apache-2.0 repositories never import, invoke, link, bundle, or copy migrator code.

The migration engine must not be added until a dedicated specification defines the supported-source matrix, semantic metadata conversion, target contract, cluster transaction, rollback, and real-source verification gates.

## 3. Safety and correctness invariants

1. **Fail closed:** reject unknown formats, versions, fields, metadata keys, encryption or compression schemes, topology states, and authorization semantics before the first write.
2. **Whole-cluster pre-flight:** convert always validates the complete expected drive set, deployment/pool/set identity, offline/quiesced state, permissions, capacity, and source fingerprints before any mutation.
3. **Source preservation:** keep mandatory source-preserving backups or immutable source copies. Never destroy the only rollback image.
4. **Transactional conversion:** use a durable prepare/validate/commit journal across every drive and system-metadata root. Never claim per-file rename is cluster-atomic.
5. **Terminal rollback boundary:** refuse rollback after any target process may have booted or mutated data.
6. **Semantic equivalence:** preserve every version ID, delete marker, inline payload, erasure layout, bitrot descriptor, encryption state, policy, and target reference exactly or reject the migration.
7. **Security:** treat source drives and metadata as untrusted input. Validate direct and wrapped reserved metadata prefixes, path confinement, symlinks, secret handling, manifest permissions, and secret-free logs.
8. **No silent downgrade:** unsupported local SSE, remote-tier, transition, or policy states must not fall back to plaintext, dropped fields, or weaker authorization.

User-facing documentation (operator guides, supported matrix summaries, and Kubernetes examples) lives in the sibling `openstor/website` repository under `content/topics/`. This repository keeps code-coupled documents: specifications, status, provenance, security policy, and the README. Update both in the same change when user-visible migration behavior changes.

## 4. Licensing and provenance

- The repository is licensed under GNU AGPLv3; see `LICENSE` and `NOTICE`.
- Preserve original copyright headers, license notices, and file-level provenance for any MinIO-derived or third-party code and fixtures.
- Preserve Apache-2.0 notices for imported public OpenStor packages such as `pkg/osxl`.
- Never move migrator code, fixtures, generated derivatives, or binaries into an Apache-2.0 OpenStor repository without a new provenance and legal review.
- Legal review is required before claiming license compatibility or shipping a public distribution.
- Release identity uses immutable UTC timestamp tags (`RELEASE.YYYY-MM-DDTHH-MM-SSZ`) for tags, GitHub release titles, and release-note version references. The GitHub release title is exactly the tag. Do not use SemVer or product version labels for migrator releases; generate the tag at release time instead of asking for a version number.
- Container image references must include the explicit registry host `ghcr.io/openstor/migrator`. Never use hostless names or publish migrator images to Docker Hub; GHCR is the only container registry.

## 5. Code structure

- Organize packages by domain responsibility with explicit constructors and no mutable global state.
- Give each file one clear responsibility. Comments describe current behavior, not PR history or migration narratives.
- Do not create `common/`, `util/`, or `misc/` dumping grounds, compatibility aliases, fallback paths, or speculative abstractions.
- Keep the CLI thin over domain packages. Secrets, conversion rules, transaction state, and validation belong in explicit domain modules.

## 6. Verification

Every change requires evidence proportional to its risk:

- Unit and table-driven tests for format decoding, metadata mapping, collision handling, and rejections.
- Negative tests proving unsupported states fail before any filesystem mutation.
- Fault injection across staging, fsync, rename, journal transitions, and system-root commit.
- Before/after content, version, delete-marker, authorization, and checksum comparisons.
- Real-source end-to-end tests on clones for every supported source release and backend.
- `go build ./...`, `go vet ./...`, `go test ./...`, `gofmt`, and applicable race tests.
- Go dependency checksums (`go.sum`) regenerated or verified against the public module proxy with a fresh empty `GOMODCACHE`; never derive or hand-edit checksums from a warm local cache, workspace checkout, or another repository. Module proxies omit symlinks and other non-module files, so local cache archives can disagree with proxy output.
- License, provenance, SBOM, and one-way dependency boundary checks.

If a test was not executed, report it as "not verified", never as "passed".

## 7. Definition of done

1. Behavior matches the dedicated migrator specification and fails closed on unsupported input.
2. No unsupported or partially converted state can be silently booted by OpenStor.
3. Source data remains preserved until a validated commit, and rollback boundaries are enforced.
4. License, provenance, and one-way repository boundaries are verified.
5. Every claimed test has actually run and unexecuted scenarios are listed explicitly.
