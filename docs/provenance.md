# Provenance ledger

OpenStor Migrator is licensed under GNU AGPLv3. The following AGPLv3-derived or
generated material is present in this repository. Source reference commit:
`https://github.com/minio/minio` at
`7aac2a2c5b7c882e68c1ce017d8256be2feea27f` (MinIO, Inc., GNU AGPLv3).

| File(s) | Upstream reference | Modification summary |
| --- | --- | --- |
| `internal/source/xl2/parse.go`, `signature.go`, `types.go` | `cmd/xl-storage-format-v2.go`, `cmd/xl-storage-format-v2-legacy.go`, `cmd/xl-storage-meta-inline.go` | Independent AGPLv3 Go implementation of the pinned XL2 1.3 envelope, strict MessagePack allowlists, canonical signature algorithm, and inline data validation. No repair path. |
| `internal/source/xl2/object.go` | `cmd/xl-storage-format-v2.go`, `cmd/bitrot-streaming.go`, `cmd/xl-storage.go` | Independent bitrot verification and erasure reconstruction of inline/system-object data for migration validation. |
| `internal/convert/minio_defaults.go` | Generated from MinIO `internal/config` default configuration at the pinned commit | Static default-value table used only to distinguish inactive MinIO defaults from active unsupported settings. |
| `internal/convert/keymap.go`, `notification.go`, `lifecycle.go`, `sourceformats.go`, `kms.go`, `serverconfig.go` | MinIO format and configuration definitions at the pinned commit | Independent strict converters for metadata keys, Webhook ARNs, lifecycle/notification XML, IAM/format/config system documents, quota normalization, and source KMS/root-credential decryption. |
| `internal/convert/object.go`, `convert.go`, `types.go`, `keymap.go` | OpenStor public `pkg/osxl`, `pkg/migration`, `pkg/s3/checksum`, and `pkg/bucket/object/lock` packages | Conversion orchestration; target OSXL and system documents are encoded only through the public Apache-2.0 target packages, and modern checksum/upload-identity/logical-parts/event-hold metadata is validated with the public target codecs without importing OpenStor internal packages. |

Container and release infrastructure (`Dockerfile`, `Dockerfile.ci`,
`.github/workflows/{docker,release,publish-release,promote-release,release-checks}.yml`,
and the release/image helpers in `scripts/`) is authored for this repository under
AGPL-3.0-only. It follows the OpenStor project registry, immutable-tag,
digest-promotion, and runtime-refresh conventions without importing or copying
OpenStor server implementation code.

Third-party Go modules are pinned in `go.mod`/`go.sum`; their own licenses apply.
The production/root `github.com/openstor/migrator` module does not depend on
MinIO modules. The nested test-only driver module under `test/e2e/driver` is
outside the production runtime boundary: it directly requires MinIO
`madmin-go/v3` (and transitively `minio-go/v7`) plus public OpenStor SDK/Admin
modules for E2E inspection, and `Dockerfile.test` builds the pinned MinIO source
for real-source E2E. Neither is part of the production `migrator` binary or its
runtime dependencies. Target OpenStor packages remain Apache-2.0; their
LICENSE/NOTICE files are copied into `Dockerfile.test` test artifacts. Legal
review and sign-off remain a release gate.
