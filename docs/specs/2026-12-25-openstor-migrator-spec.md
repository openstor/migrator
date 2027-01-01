# OpenStor Migrator Phase 6 Specification

**Status:** Normative specification for Phase 6 implementation
**Date:** 2026-12-25
**Repository:** `openstor/migrator` (GNU AGPLv3)
**Related specifications:**

- [`openstor/openstor` server modularization and OSXL 1.0 master specification](https://github.com/openstor/openstor/blob/main/docs/specs/2026-12-24-openstor-server-modularization-spec.md)
- [`OSXL 1.0` indexed metadata specification](https://github.com/openstor/openstor/blob/main/docs/specs/2026-12-24-openstor-xl-meta-indexed.md)

This specification replaces the deferred Phase 6 gate of the server plan with a
standalone contract. It is intentionally narrow and fail-closed. It does not
change the Apache-2.0 OpenStor product repositories except for the minimal,
target-owned public migration contract described in §2.3.

## 1. Purpose, scope, and non-negotiable boundaries

OpenStor Migrator converts a supported, offline MinIO deployment on disk into a
bootable OpenStor deployment using the native OSXL 1.0 format. The first
supported source family is a pinned MinIO `main` build running a four-node,
single-drive-per-node erasure cluster created and seeded by the mandatory real
source end-to-end harness.

The following boundaries are mandatory:

1. **One-way dependency boundary.** The production/root
   `github.com/openstor/migrator` module may import only the public Apache-2.0
   packages `github.com/openstor/openstor/pkg/osxl`, `pkg/migration`,
   `pkg/s3/checksum`, and `pkg/bucket/object/lock` described in §2.3. It must
   not import OpenStor `internal/` packages or duplicate target persistence
   schemas. The nested test driver module under `test/e2e/driver` is outside
   this production boundary and carries test-only MinIO/provenance
   dependencies; `Dockerfile.test` builds the pinned MinIO source only for
   real-source E2E. Neither is a production runtime dependency of the
   `migrator` binary. `openstor/openstor`, `openstor-cli`, `openstor-sdk`, and
   `openstor-kits` must never import, invoke, link, or bundle migrator code.
2. **Fail closed.** Unknown formats, versions, fields, metadata keys, policies,
   encryption schemes, compression layouts, topology states, or unsupported
   features cause a blocking preflight error before the first source mutation.
3. **Offline source.** The source MinIO cluster must be cleanly stopped and
   quiesced. The migrator validates an exclusive offline view and revalidates
   the complete source fingerprint before commit. It never coordinates a live
   MinIO cluster.
4. **Source preservation.** A complete, verified source backup is mandatory
   before staging. Source files and data directories remain byte-for-byte
   unchanged until the durable commit intent. No data-plane bytes are
   re-encoded in the in-place mode.
5. **Whole-cluster conversion.** conversion is an all-drive operation. A
   missing, duplicate, mixed, or inconsistent drive fails the entire run. There
   is no partial migration of one drive, one bucket, or one object version.
6. **No silent downgrade.** Unsupported encryption, policy, authorization,
   version, inline, or transition state is rejected; it is never converted to
   weaker or plaintext behavior.
7. **License isolation.** The migrator and any MinIO-derived implementation are
   GNU AGPLv3. The target OpenStor contract packages remain Apache-2.0. Legal
   review remains a release gate as described in §7.

Out of scope for this specification and initial implementation:

- Live/online migration while MinIO is serving traffic.
- S3-copy or re-encoding migration for unsupported layouts (a separate future
  mode; this specification only defines in-place offline conversion).
- FS, gateway, NAS, `xl-single`, JSON `xl.meta` v1, and XL2 versions older than
  the pinned supported source format.
- External KMS, SSE-KMS, LDAP, etcd/CoreDNS/federation, OPA, non-Webhook
  notification targets, replication/ILM remote targets, and transitioned or
  free-version objects.
- Rolling mixed-version operation of source or target during conversion.

## 2. Supported source and target contract

### 2.1 Initial supported source matrix

The source is identified by exact source commit, build outputs, on-disk format,
and topology. Floating `main` is never accepted without an exact commit pin.

| Dimension | Initial supported value |
| --- | --- |
| Source repository | `https://github.com/minio/minio` |
| Source commit | `7aac2a2c5b7c882e68c1ce017d8256be2feea27f` (pinned in `test/e2e/sources.json`) |
| Source binary | Built from that commit in `Dockerfile.test`; no downloaded release binary |
| Backend | Erasure XL, `format.json` `format: "xl"`, `xl.version: "3"` |
| Topology | 4 nodes, 1 drive per node, 1 Server Pool, 1 erasure set, 4 drives |
| Distribution algorithm | `SIPMOD+PARITY` (the pinned MinIO main default) |
| Object metadata format | XL2 header major 1 minor 3; indexed metadata version 3 |
| Drive identity | Four unique drive UUIDs in the set, matching each drive's `format.json` `this` |
| Erasure geometry | Valid geometry accepted by both source and `pkg/osxl`; mandatory E2E fixture uses the pinned MinIO default (`2` data + `2` parity on four drives) |
| Data layout | Standard `bucket/object/xl.meta` plus `bucket/object/<dataDir>/part.N` data directories, and inline data in `xl.meta` |
| Source availability | Cleanly stopped, offline, read-only-consistent; all four drives present |
| Initial target OpenStor commit (historical reference) | `5de4f9c738e9aeebd5cf670776e6bcaf2d8a855c` (initial historical run only; superseded by current E2E pin below) |
| Current E2E target OpenStor commit | `8653d37ae007db17b37779b2c34ffd51d1a6096b` (pinned in `Dockerfile.test`, `test/e2e/sources.json`, `run-e2e.sh` and `.github/workflows/e2e.yml`; built from source, no release binary) |
| Current target module pin | `github.com/openstor/openstor v0.0.0-20270101021057-8653d37ae007` (commit `8653d37ae007`) in `go.mod`, providing the public Apache-2.0 `pkg/osxl`, `pkg/migration`, `pkg/s3/checksum`, and `pkg/bucket/object/lock` packages; `migration.TargetFormatVersion` remains `1`. Refreshed with `go get` via `https://proxy.golang.org` using a fresh empty module cache (`go.sum` verified) |
| Target migrator | Built from the migrator commit under test with the public target packages pinned by the module graph |

A source deployment that does not match every row is rejected with an explicit
blocking report. Supporting another source release, backend, pool/set topology,
or format version requires extending this matrix and adding mandatory
real-source E2E coverage for that row; it is not implied by supporting the
initial row.

### 2.2 Initial supported features and explicit rejections

Supported initial features (all must be exercised by unit or E2E coverage):

- Unversioned buckets, versioning-enabled buckets, versioning-suspended buckets,
  null version IDs, multiple versions, and delete markers including historical
  delete markers.
- Zero-byte objects, inline objects (including a present zero-length inline
  value), external erasure objects, completed multipart objects with multiple
  parts, and objects spanning multiple erasure blocks.
- User metadata, standard S3 metadata headers, tags, content type/encoding,
  object lock/retention/legal-hold metadata, and ETag/part metadata preserved
  exactly.
- Compression layouts whose `PartIndices` are entirely absent/empty and whose
  codec and `PartActualSizes` are supported by the target. Any non-empty
  `PartIndices` is rejected because OSXL 1.0 does not represent that field.
- SSE-C objects and local SSE-S3 objects using the local master-key scheme.
  SSE-C metadata is structurally validated and read back with the original
  client key; local SSE-S3 requires a verified local master key and target
  readback.
- Bucket metadata: versioning, object lock, policy, expiration lifecycle rules
  without transitions, tagging, quota, AES256 bucket encryption, and Webhook
  notification configuration whose target ID exists.
- Native IAM users, groups, policies, policy mappings, and service accounts
  stored as system objects; encrypted or plaintext IAM/config documents using
  supported local/root-credential protection only.
- Supported server configuration subsystems: `credentials`, `region`,
  `storage_class`, `api`, `compression`, `identity_openid`, `scanner`, `heal`,
  `logger_webhook`, `audit_webhook`, and `notify_webhook` (Webhook only).
  Every key is validated against the target contract; unsupported active
  keys/subsystems are rejected.
- Modern object state only when present under the exact versioned
  MinIO-namespaced keys in §3.4 and fully valid under the public target codecs:
  checksum metadata, multipart part checksum state, completed upload identity,
  the logical-parts marker, and Object Lock event-hold state. Values are
  validated as a coherent group against the object version, logical size, and
  bucket/object identity before conversion.

The following are explicitly rejected, with a blocking preflight error and zero
writes:

- Non-erasure backends, gateways, `xl-single`, multi-drive-per-node, multiple
  server pools, multiple erasure sets, or any topology other than §2.1.
- XL2 versions other than major 1 minor 3; legacy JSON `xl.meta`/`xl.json`;
  `LegacyType`/`V1Obj` entries; unknown header/meta versions; non-canonical
  metadata order; duplicate version IDs including duplicate `null`; corrupt
  CRC/signature/msgpack; trailing bytes; unknown payload fields; any source
  repair behavior.
- Any non-empty `PartIndices`, unknown compression codec, inconsistent
  `PartSizes`/`PartActualSizes`/ETags/parallel arrays, unknown erasure/bitrot
  algorithm, invalid `ErasureIndex`/`ErasureDist`, mismatched geometry/M/block
  size across drives, missing part files, wrong shard/bitrot file sizes, or
  bitrot verification failures.
- Transition/free-version entries, transition metadata/references, active
  restore/transition states, or any transition target. These are rejected
  rather than guessed or downgraded.
- SSE-KMS/external KMS and unknown sealing algorithms; missing or mismatched
  local master keys for local SSE-S3 objects.
- Replication configurations, bucket targets/remote targets, ILM target
  configuration, non-Webhook notifications, notification ARNs not mapped by
  the explicit allowlist, LDAP, etcd, OPA, site replication, batch jobs, Lambda
  targets, and all other unsupported server config subsystems.
- Active or incomplete multipart uploads under `.minio.sys/multipart`, durable
  pending operations/MRF entries, `.trash` content, healing trackers, deleted
  bucket markers, replication resync state, external event queues, symlinks or
  special files in source roots, and unknown durable files under
  `.minio.sys`.
- Unknown, non-default, or colliding metadata keys; direct or wrapped reserved
  metadata prefixes in `MetaUser`; unknown bucket metadata fields/format
  versions; malformed policy XML/JSON; unknown IAM fields; duplicate or
  non-canonical source ordering/history.
- Unsupported or malformed modern object state: MinIO internal `crc` metadata
  (it is opaque/bitrot-related and is never converted into an S3 logical
  checksum), active multipart checksum markers in `MetaUser`, unknown versions
  or fields of the versioned checksum/part/identity/logical-parts/event-hold
  metadata, inconsistent state, or any such state on a delete marker. Existing
  OpenStor-prefixed keys in source metadata are rejected rather than passed
  through. No unsupported field is silently dropped.
- Existing `.openstor.sys` target root content, a target path that collides
  with staged output, a source root containing the backup/state directory, or a
  source fingerprint change between check/staging/commit.

### 2.3 Target contract selection

The target contract has two public, target-owned parts in
`github.com/openstor/openstor`:

1. **`pkg/osxl` (existing Apache-2.0 leaf).** It is the sole target codec for
   object `xl.meta` metadata: fixed 34-byte headers, OSXL envelope, canonical
   ordering, signatures, inline data, strict validation, and encode/decode.
2. **A minimal target-owned migration contract package,**
   `github.com/openstor/openstor/pkg/migration` (new Apache-2.0 public package
   in the OpenStor module). It owns strict validation/encode/decode for the
   target system documents and target system-object physical encoding:

   - `format.json` target topology/format v3 and `backend-encrypted` marker.
   - Target bucket metadata (`buckets/<bucket>/.metadata.bin` format/version 1)
     including target parsing/validation of policy, lifecycle, object lock,
     versioning, bucket encryption, tagging, quota, notification, and target
     configuration.
   - Target IAM documents (users, groups, policies, policy mappings, service
     accounts, IAM format) with target-compatible JSON schemas and validators.
   - Target server configuration JSON (`config/config.json`) with the allowed
     subsystem/key/type matrix and target validation.
   - Target Webhook notification configuration and target ARN parsing.
   - Target system-object encoding for `.openstor.sys` documents: given the
     validated target document bytes and target topology, produce per-drive
     OSXL metadata and inline/data placement using OpenStor's current erasure
     and bitrot format, with target `SaveConfig`/max-parity semantics, so
     target system objects are readable by OpenStor without an online import
     step.

   The package must expose a compile-time `TargetFormatVersion = 1`, strict
   decoders that reject unknown/duplicate/trailing fields and unsupported
   versions, deterministic encoders, and pure functions with no globals,
   runtime server bootstrap, or network access. It may import target internal
   domain packages inside the OpenStor module, but no OpenStor server package
   may import `pkg/migration`. Its allowed edges must be recorded in the
   OpenStor package boundary manifest, and it must not become a general
   public-config/IAM persistence framework.

   `openstor/migrator` pins this package through `go.mod` and records
   `TargetFormatVersion` and the pinned OpenStor commit in every migration
   manifest. A target contract mismatch is a blocking preflight error. The
   current target module pin is `8653d37ae007` (`v0.0.0-20270101021057-8653d37ae007`), refreshed via `go get`
   against `https://proxy.golang.org` with a fresh module cache and verified in
   `go.sum`.

   To validate the versioned object metadata codecs without duplicating target
   schemas or importing OpenStor internal packages, the migrator also imports
   the public Apache-2.0 leaf packages `github.com/openstor/openstor/pkg/s3/checksum`
   and `github.com/openstor/openstor/pkg/bucket/object/lock`. Those packages
   have no storage-engine or handler imports and provide the strict codecs used
   by the target server. `migration.TargetFormatVersion` remains `1`: no OSXL
   version change and no new target document contract are introduced. The
   package boundary check allows exactly `pkg/osxl`, `pkg/migration`,
   `pkg/s3/checksum`, and `pkg/bucket/object/lock`; all other OpenStor package
   imports are forbidden.

## 3. On-disk conversion contract

### 3.1 Disk layout and system-root rename

On every converted drive, durable paths are mapped as follows:

| Source path | Target path | Rule |
| --- | --- | --- |
| `.minio.sys/` | `.openstor.sys/` | Replace durable source system root with target system root; remove/rename old root only at commit |
| `.minio.sys/format.json` | `.openstor.sys/format.json` | Decode source format v3, validate topology, encode target format v3 |
| `.minio.sys/backend-encrypted` | `.openstor.sys/backend-encrypted` | Validate/decrypt source config with source credentials; emit target marker/data through target contract |
| `.minio.sys/config/config.json` | `.openstor.sys/config/config.json` | Typed target config conversion |
| `.minio.sys/config/iam/**` | `.openstor.sys/config/iam/**` | Typed IAM conversion; preserve relative paths |
| `.minio.sys/buckets/<bucket>/.metadata.bin` | `.openstor.sys/buckets/<bucket>/.metadata.bin` | Typed bucket metadata conversion |
| `bucket/object/xl.meta` | `bucket/object/xl.meta` | XL2 1.3 decode → OSXL 1.0 encode; data directories untouched |
| `bucket/object/<dataDir>/part.N` | same path | Byte-for-byte unchanged; verified before commit |
| Directory object suffix `__XLDIR__` | same path | Preserve |

Ephemeral or unsupported system paths are handled explicitly:

- `.minio.sys/buckets/.usage-cache.bin`, `buckets/*/.usage-cache.bin`-style
  derived usage caches, and `.metacache/**` are derived caches. They may be
  omitted only when the preflight proves they are derived and no durable state
  references them; omission is recorded in the migration manifest. The target
  rebuilds them.
- `.minio.sys/multipart/**` must be empty; any active/incomplete multipart
  upload is a blocking error (completed multipart objects are ordinary
  `xl.meta` objects and are supported).
- `.minio.sys/tmp/**`, `tmp/.trash/**`, `buckets/<bucket>/.trash/**`,
  `.healing.bin`, `.background-heal.json`, MRF/replication-resync/site
  replication/deleted-bucket state, and `config/history/**` are unsupported
  when non-empty; preflight rejects them. No durable state is silently dropped.
- Any other unrecognized path under `.minio.sys` is an unknown durable file and
  is rejected.

Object bucket directories and object data directories keep their names. The
migrator must reject a source root containing any symlink or non-regular file
in a location it will inspect or write.

### 3.2 `format.json` and topology

Source `format.json` is decoded strictly as the pinned XL V3 schema. The
migrator must reject unknown fields, wrong `version`/`format`, invalid UUIDs,
duplicate drive UUIDs, inconsistent `sets`, inconsistent `this`, or
`distributionAlgo` outside the supported matrix.

Target `.openstor.sys/format.json` is emitted by the target contract and must
contain the equivalent target XL V3 topology:

- Preserve the deployment ID, the set/drive UUID ordering, each drive's `this`
  UUID, and `distributionAlgo` without inventing or reordering disk identities.
- The target drive index for a drive is its 1-based position in the single
  set in `sets`; each drive's `this` must appear exactly once in that set.
- Target `format` is `xl`; target `xl.version` is `3`; target fields are
  re-encoded and validated by `pkg/migration` and by OpenStor startup in E2E.

### 3.3 Source `xl.meta` decoding and OSXL encoding

The source parser is derived from the pinned MinIO AGPLv3 source and lives in
the AGPL migrator. It must strictly decode XL2 1.3:

- Validate the `XL2 ` magic, major/minor `(1,3)`, msgpack bin32 metadata block,
  fixed CRC32-of-XXHash64 metadata checksum, header/meta versions (`3`), entry
  count bounds, exact MessagePack consumption, and trailing inline section.
- Validate every source header tuple and payload against a complete field
  allowlist. Reject unknown fields, wrong types, invalid flags, `LegacyType`,
  `V1Obj`, `FreeVersion`, unknown metadata/erasure/checksum values, negative or
  overflowing lengths, malformed parallel arrays, and corrupt signatures.
- Validate the source signature for every entry before trusting it. Source
  signatures use MinIO's deterministic algorithm; independently recompute them
  during decoding and reject mismatches.
- Decode source inline data v1 strictly. Do not call MinIO's repair path.
  Reject malformed maps, empty keys, duplicate keys, trailing bytes, unknown
  keys, missing/orphan keys, and keys that do not canonicalize to the matching
  version ID (`null` or lowercase UUID).
- Validate every entry in every `xl.meta` across all four drives. For a given
  version, all drives must agree on type, version ID, ModTime, source
  signature, metadata semantics, erasure M/N/block size, and part arrays; only
  the per-drive `ErasureIndex` (and permitted per-drive distribution position)
  may differ.

Conversion to OSXL 1.0 uses `pkg/osxl` for all target encoding and validation;
the migrator must never write an OSXL envelope by hand.

#### Version and field mapping

| Source field/model | Target model | Rule |
| --- | --- | --- |
| XL2 envelope/header tuple | OSXL envelope/fixed header | Rebuild through `osxl.BuildHeader`; target header starts with OSXL magic/version and has zero reserved bytes |
| `VersionID`, `ModTime`, `Type` | Same fields | Preserve UUID bytes including all-zero `null`; reject duplicates and invalid/null conflicts |
| `ErasureAlgorithm`, `ErasureM/N`, `ErasureBlockSize`, `ErasureIndex`, `ErasureDist`, `BitrotChecksumAlgo` | `osxl.Object` erasure fields | Preserve exact supported values; validate geometry, distribution permutation, per-drive index, block size, and `HighwayHash` mapping |
| `Size`, `PartNumbers`, `PartSizes`, `PartActualSizes`, `PartETags` | Same `osxl.Object` arrays | Preserve values exactly; enforce equal lengths, positive ordered part numbers, bounds, and `Size` consistency |
| `PartIndices` | Not representable in OSXL 1.0 | Accept only when the field is absent or every index is nil/empty; otherwise reject |
| `MetaSys`, `MetaUser` | Mapped `osxl.Object.MetaSys`, `osxl.MetaUser` | Apply §3.4 key table, collision checks, and reserved-prefix policy |
| `WrittenByVersion` | Not representable in OSXL 1.0 | Validate it is a known positive source version value; record it only as provenance metadata in the manifest, never as target payload semantics; reject unknown/implausible non-positive values |
| Delete marker payload | `osxl.DeleteMarker` | Preserve version ID, ModTime, and mapped `MetaSys`; reject unknown fields |
| Source signature | New OSXL signature | Recompute target signature only after semantic validation and metadata mapping; never copy source signature |
| Source canonical order | Target canonical order | Validate source order and require the target version-ID sequence to be identical after conversion; reject ambiguous equal-ModTime or tie-break changes rather than reorder history |
| Inline trailing map | `osxl.InlineData` | Validate source map, remap keys to canonical `null`/lowercase UUID, preserve values per drive, and derive `FlagInlineData` from presence |
| Source flags | Target flags | Derive target `FlagUsesDataDir`/`FlagInlineData` from final object/transition/inline state through `osxl.BuildHeader`; reject unknown source flag bits and any transition/free-version flag |

Ordering preservation is mandatory: the source's latest entry, historical
delete markers, successors, and version listing order must be semantically
identical after conversion. In particular, equal-ModTime histories whose
source order would differ under OSXL's canonical comparator are rejected with
an explicit ambiguous-history error unless the target representation preserves
the exact source semantics (in which case the proof must be tested).

### 3.4 Metadata key/value mapping and injection defense

Mapping is table-driven, case-aware, and exhaustive; prefix rewriting alone is
forbidden.

- Reserved source keys use `X-Minio-Internal-` / `x-minio-internal-` and map
  to the exact target key spelling recognized by OpenStor, using
  `X-OpenStor-Internal-` / `x-openstor-internal-`. Every mapped key must be
  recorded in a code-owned table with source key, target key, value codec,
  target validator, and tests. Unknown reserved keys are rejected.
- Known mappings include SSE metadata
  (`X-Minio-Internal-Server-Side-Encryption-*` →
  `X-OpenStor-Internal-Server-Side-Encryption-*` with exact sealed
  values/suffixes validated by the target), compression metadata
  (`compression`, `actual-size`), replication status/timestamp metadata where
  supported by the target, and the validated modern object state rows below.
- The source inline sentinel `x-minio-internal-inline-data` is not copied as
  target `MetaSys`; target inline state is represented solely by the OSXL
  inline map/presence and derived flags.
- **MinIO internal `crc` is rejected.** The source key
  `x-minio-internal-crc` is opaque/bitrot-related metadata, not an S3 logical
  checksum. It is never mapped to a logical-checksum target key, never dropped,
  and never passed through under an invented target prefix. A source that
  contains it is blocked before writes.
- **Modern versioned object state mappings** are explicit, case-insensitive
  source-key matches with exact canonical target keys. Values are preserved
  byte-for-byte after strict validation; no unknown fields or partial state are
  copied or dropped.

| MinIO source key (case-insensitive) | Target key | Required validation and cross-key rules |
| --- | --- | --- |
| `x-minio-internal-s3-checksum-v1` | `X-OpenStor-Internal-S3-Checksum-V1` | Strict target V1 codec; supported algorithm/type matrix; valid base64 digest length; composite digest carries a positive part count and rejects CRC64NVME composite |
| `x-minio-internal-s3-part-checksums-v1` | `X-OpenStor-Internal-S3-Part-Checksums-V1` | Strict target V1 codec; non-empty consecutive parts starting at 1; unique positive numbers, non-negative sizes and raw digest lengths; must accompany checksum metadata; totals target logical object size; finalization must equal the checksum metadata digest and algorithm/type; state must match the converted physical object layout: unmarked state matches physical part numbers and logical per-part sizes, while marker-compacted state matches multi-part physical layout exactly or is physical part 1 covering the whole logical object size |
| `x-minio-internal-s3-upload-identity-v1` | `X-OpenStor-Internal-S3-Upload-Identity-V1` | Strict target V1 codec; `Completed` must be true; bucket/object equal the converted object; version ID/null state matches the converted object version (lowercase UUID for a nonzero version) and converted bucket versioning state for a zero version (empty/false unversioned form only for an unversioned bucket; literal `null`/true form only for a versioning-enabled or suspended bucket) |
| `x-minio-internal-s3-logical-parts-v1` | `X-OpenStor-Internal-S3-Logical-Parts-V1` | Canonical base64 SHA-256 marker equal to `checksum.LogicalPartStateMarker` of the raw part-state value; requires valid part-state metadata; multi-part state requires a matching completed upload identity |
| `x-minio-internal-s3-event-hold-v1` | `X-OpenStor-Internal-s3-event-hold-v1` | Strict target event-hold codec; valid mode (`GOVERNANCE`/`COMPLIANCE`), state (`ON`/`OFF`), and bounded single-unit duration; ON requires a duration; OFF requires nonzero `HighWater` and `ReleasedAt`; object versions only; the converted bucket must have Object Lock enabled from its converted object-lock configuration (not the legacy `LockEnabled` boolean) |

- Checksum metadata, part state, logical-parts marker, upload identity, and
  event-hold metadata are all rejected on delete markers. Multi-part checksum
  state without checksum metadata, composite checksum metadata without part
  state, a checksum digest mismatch, an invalid marker hash, an incomplete or
  mismatched identity, a part-state physical layout or marker-shape mismatch,
  a zero-version identity/versioning mismatch, event-hold state on a bucket
  whose converted object-lock configuration is absent/disabled, or
  malformed/unsupported event-hold state blocks the migration before any write.
- Logical object size derivation follows target `crypto.GetActualSize`:
  compressed objects use the target internal `actual-size` metadata, encrypted
  non-compressed objects use decrypted size, and legacy plaintext objects fall
  back to part size when actual sizes are absent. Part-state totals and
  per-part state sizes must remain coherent with that layout and with the
  converted physical parts; malformed compressed or encrypted layouts reject.
- Source keys already using the `X-OpenStor-Internal-` / `x-openstor-internal-`
  prefix are rejected rather than passed through, even when their shape looks
  valid. `x-minio-multipart-checksum` and `x-minio-multipart-checksum-type` in
  `MetaUser` are rejected as active multipart checksum markers. Active
  `.minio.sys/multipart` upload state remains a blocking error.
- The pinned real MinIO source does not emit the exact versioned `s3-*-v1`
  source keys in the table above; support is therefore proven with synthetic
  conversion fixtures and target codec round trips. Real-source E2E scenarios
  for these rows, and for rejection of a real source object carrying `crc`,
  remain not verified until executed against the pinned MinIO cluster and the
  modern OpenStor target.
- Transition/restore/free-version keys, tier keys, `transition-reference`,
  `transition-delete-intent`, `transition-restore-parts`, and any key that
  would create or modify transition state are rejected.
- Apply case-insensitive collision detection after mapping: if two source keys
  (including case variants or an existing OpenStor-prefixed key) map to the
  same target key, reject the entire migration.
- Treat both `MetaSys` and `MetaUser` as untrusted. Reject any `MetaUser` key
  or value key that, case-insensitively, is or begins with reserved prefixes or
  their wrapped forms: `x-minio-internal-`, `x-openstor-internal-`,
  `x-amz-meta-x-minio-internal-`, `x-amz-meta-x-openstor-internal-`. Never
  silently strip or reinterpret such input.
- User metadata keys/values not reserved are preserved, subject to target
  metadata-size/UTF-8 rules. Values for internal keys are parsed/validated
  according to the key's typed codec, not blindly copied.

### 3.5 Inline data and data placement

For every object version on every drive:

- Inline bytes are copied byte-for-byte from the source trailing v1 map to the
  target `osxl.InlineData` map. No data-plane re-encoding occurs.
- The target key set must exactly equal the source key set canonicalized to
  `null` or lowercase UUID; reject missing, extra, orphan, duplicate, or
  non-canonical keys.
- Presence (including a present zero-length value) matches `FlagInlineData`;
  an inline version must not carry `FlagUsesDataDir`, and an external version
  must carry `FlagUsesDataDir` according to the target formula. Delete markers
  have zero flags and zero block counts.
- For external versions, every required `part.N` must exist on every drive with
  the expected physical size computed from source erasure geometry/bitrot
  algorithm, and the data directory must not be shared inconsistently across
  versions. Verify source bitrot checksums for every part and inline payload
  before commit; any mismatch rejects the whole migration.
- Data directories are never renamed, rewritten, truncated, or deleted by the
  conversion. Only target metadata files/system roots are staged and committed.

### 3.6 Compression and local encryption

- Compression metadata is accepted only when the codec is in the target's
  supported codec set, `PartIndices` is empty/absent, the target internal
  `actual-size` metadata is present and non-negative, `PartActualSizes` is
  consistent with every part/logical size, and the target contract confirms
  the compressed layout is representable. Otherwise reject with an explicit
  compression blocker and require the separate authenticated S3-copy mode.
- Encrypted non-compressed objects must have a valid target decrypted size for
  the whole encrypted payload or, for encrypted multipart objects, for every
  physical part; per-part logical sizes and part-state totals must be coherent
  with that decrypted size. Invalid encrypted stream sizes reject before writes.
- SSE-C metadata preserves the source algorithm identifier, IV, and sealed-key
  values after prefix mapping, validates exact algorithm/version and per-version
  consistency, and is verified by target readback with the client key.
- Local SSE-S3 requires a target-compatible local master key. The migrator
  accepts key material only through a protected file/environment input, never
  in argv/logs/manifests. Before commit it validates the key ID, 64-hex key
  material, sealed metadata structure, and that every encrypted version can be
  represented/validated; target E2E readback proves decryption and plaintext
  checksums for every encrypted version. Missing/mismatched keys, mixed
  unknown schemes, and all KMS variants reject the migration.
- Unknown encryption metadata, mixed plaintext-with-internal-encryption
  markers, and malformed sealed values reject before any write.

### 3.7 Bucket metadata, IAM, server config, notifications, and ARNs

Target system documents are converted semantically through `pkg/migration`;
the migrator must not rename raw binary `.metadata.bin` or copy raw JSON/XML
without decoding and validating.

- **Bucket metadata.** Source `.metadata.bin` must be format 1/version 1 with
  strict field coverage. Decode every field into a typed source document, map
  to target `BucketMetadata`, and re-encode through the target contract. Target
  updated-at timestamp fields that do not exist in OpenStor are explicitly
  listed as known non-semantic drops and recorded in the audit manifest; the
  source `Created` and config documents are preserved. Unknown fields or a
  different binary format/version reject.
- **Bucket config documents.** Parse and validate policy JSON, notification
  XML (Webhook only), lifecycle XML (expiration rules only; any transition
  rejects), object-lock XML, versioning XML, encryption XML (AES256 only; KMS
  rejects), tagging XML, quota JSON, and empty target placeholders. Any
  non-empty replication config, bucket targets, target metadata, or unknown
  config rejects.
- **IAM.** Decode every user identity, group, policy document, mapped policy,
  service account, and IAM format file with strict JSON field allowlists.
  Validate policy statements/actions/resources/conditions/principals with
  target policy code. Preserve access keys, secret keys, statuses, group
  membership, policy names, policy versions/dates, and service-account binding.
  Known MinIO-only `updatedAt` fields absent from target IAM types are
  explicitly recorded as non-semantic audit drops; unknown fields reject.
  Unsupported IAM document kinds (for example non-empty STS state) reject unless
  explicitly added to the matrix.
- **Server config.** Decode `config/config.json` and all supported subsystem
  key/values. Accept only keys/subsystems supported by OpenStor and listed in
  §2.2; reject unknown keys, unsupported active subsystems, non-Webhook
  targets, and malformed values. Preserve supported values exactly; convert
  MinIO-specific environment/endpoint names only where the target contract
  defines an explicit mapping. `config/history` is rejected when non-empty.
- **ARNs and policies.** Use typed policy/ARN parsing, not string replacement.
  Standard `arn:aws:*` values are preserved byte-for-byte. Only explicit
  supported extension mappings are allowed (for example MinIO Webhook event
  ARN `arn:minio:sqs:<region>:<id>:webhook` → target
  `arn:openstor:sqs:<region>:<id>:webhook` when the target Webhook target ID
  exists). Unknown `arn:minio:*`, `arn:openstor:*` source extensions, unknown
  actions/conditions/principals, unresolved target IDs, replication/ILM/tier
  targets, and policies that would be weakened or dropped reject the whole
  migration.
- **Target system objects.** Every durable target system document
  (`config.json`, IAM docs, bucket `.metadata.bin`, notification/target state)
  is emitted as a valid `null`-version target object under `.openstor.sys`
  through `pkg/migration`'s target system-object encoder, preserving source
  semantic timestamps/ModTime where target behavior depends on them. The
  encoder uses the target erasure geometry/bitrot format/max-parity placement
  and validates the resulting per-drive OSXL metadata and data/inline shards.
  Target server startup in E2E proves OpenStor reads every emitted system
  object.

## 4. Command-line and transaction model

### 4.1 Commands and exit codes

The binary is `migrator`. The initial command set is:

- `migrator check --source-root <root>...` — mandatory read-only preflight;
  scans all supplied roots, requires exactly the complete supported four-drive
  set, prints a human report and optional JSON report, and never writes source
  or target roots.
- `migrator convert --source-root <root>... --state-dir <dir> --backup-dir <dir> [secret flags]`
  — always performs the full check, creates/verifies backup, stages, validates,
  commits, and finalizes. It refuses to start if any blocker exists.
- `migrator verify --source-root <root>... --state-dir <dir>` — read-only
  verification of committed target drives against the durable manifest,
  target contract, OSXL parser, and target document decoders.
- `migrator recover --state-dir <dir>` — resumes a durable transaction per §4.5.
- `migrator rollback --state-dir <dir>` — only discards pre-commit staging when
  no commit intent exists; refuses after commit intent.

Exit codes: `0` success; `1` usage/internal error; `2` preflight blocker or
unsupported source; `3` integrity/fingerprint/rollback-boundary refusal; `4`
recoverable transaction/I/O failure requiring `recover`. Reports never contain
secret values.

Secret inputs (source/target root credentials for encrypted documents, local
SSE-S3 master key) are accepted only via protected files (mode `0600`) or
explicit environment variables; they are never written to state/backup
manifests, reports, logs, or command output.

### 4.2 Mandatory preflight

`check` and the internal preflight of `convert` must validate, before any
write outside the state directory:

1. Complete expected drive set, unique roots, non-symlink root paths, distinct
   backing devices, matching deployment ID, UUID set order, and drive
   identities; reject extra/missing/duplicate drives.
2. Exact source format/build identity recorded in the source manifest; verify
   source `format.json`, every `xl.meta`, every system document, every bucket
   and object, all data descriptors, physical data sizes, inline maps,
   reserved-key table, policy/ARN/IAM/config semantics, and unsupported state
   matrix.
3. Full source fingerprint manifest (relative path, type, size, mode, and
   SHA-256 for every file) and a stable read-only snapshot check. Revalidate
   the complete fingerprint before commit; any drift aborts before commit.
4. Target roots contain no pre-existing `.openstor.sys`, no collision paths,
   and sufficient free space for staging plus backup; state and backup paths
   are outside all source/target roots, non-symlink, and safe.
5. Permissions, free space, symlink/special-file scan, unreadable files,
   corrupt metadata, and output capacity. Every blocker is reported with a
   stable code and path, and the run performs zero source writes.

### 4.3 Backup and staging

`convert` requires a new, empty `--backup-dir` outside source/target roots. It
copies every source file/regular directory needed for exact source restoration
to the backup tree, fsyncs files and directories, verifies every SHA-256/size
against the source manifest, and stores a `0600` backup manifest containing
hashes, original modes, drive identities, and contract/source build metadata.
Backup directories are `0700`; backup files are restricted `0600` while
recording original modes for restoration. Backup failure aborts before staging.

Staging never mutates source paths. It writes target files to transaction-owned
temporary paths on the same drive/filesystem (for example sibling
`.xl.meta.migrator-<id>.stage` files and a per-drive
`.openstor.sys.migrator-<id>.stage` tree), including target system objects and
converted user `xl.meta` files. Every staged file is fsynced and its directory
is fsynced. The complete staged set across all drives is validated with
`pkg/osxl`, the target contract, cross-drive consistency checks, data-file
checks, and expected hashes before commit intent.

### 4.4 Durable journal and cluster commit

The state directory contains an exclusive process lock, the migration manifest,
the source fingerprint snapshot, the backup manifest reference, and a durable
JSON journal with file mode `0600` in a `0700` directory. Journal states are:

`INITIALIZED` → `BACKUP_VERIFIED` → `STAGING` → `STAGED` → `VALIDATED` →
`COMMIT_INTENT` → `COMMITTING` → `COMMITTED` (with terminal
`ROLLED_BACK`/`FAILED_PRE_COMMIT` only before `COMMIT_INTENT`).

Before `COMMIT_INTENT`, source files are untouched. `COMMIT_INTENT` is written
and fsynced only after the complete target set validates. From that instant,
rollback is permanently forbidden; the only recovery is forward completion.
Commit applies deterministic recorded operations, with write-ahead journal
updates and fsync/rename/directory fsync for each step: for each drive, swap
the staged target system root into `.openstor.sys`, move the old `.minio.sys`
to a transaction-named trash path, rename staged `xl.meta` files over their
source files, and finally remove the transaction trash/old system root. A
crash at any step is recovered idempotently from expected hashes: already
committed renames match target hashes, pending renames complete, and old source
paths are not resurrected. The cluster is not considered ready for target boot
until `COMMITTED` is durable and `verify` succeeds. The target boot boundary is
the operator's start after `COMMITTED`; running OpenStor against a mixed
pre-commit state is invalid and fails closed on OSXL validation.

### 4.5 Recovery and rollback

`recover` acquires the state lock, validates manifest/fingerprints/backup, and:

- In `INITIALIZED`, `BACKUP_VERIFIED`, `STAGING`, or `STAGED`: if source
  fingerprints match the original, remove transaction staging paths, mark
  `ROLLED_BACK`, and leave source untouched; otherwise report an integrity
  blocker and perform no destructive action.
- In `VALIDATED` before `COMMIT_INTENT`: complete validation and either commit
  only if explicitly requested by `convert`/`recover --commit`, or discard
  staging with `ROLLED_BACK`.
- In `COMMIT_INTENT` or `COMMITTING`: ignore rollback requests, verify
  source/backup/staged hashes, and roll forward to `COMMITTED`.
- In `COMMITTED`: verify target manifest and leave state unchanged; refuse
  rollback.

`rollback` never restores over a committed target. If a post-commit disaster
recovery is required, the operator restores the verified backup manually on
offline drives after stopping all target processes; the CLI still refuses to
call this a rollback transaction.

## 5. Security requirements

- Treat every source file, metadata map, policy, config, and system object as
  untrusted input. Enforce path confinement, reject symlinks/special files,
  reject `..`/NUL/overlong components, and never follow links while copying or
  committing.
- Validate all metadata keys/values and reserved-prefix injection rules on both
  source and final target state; never strip suspicious values silently.
- Keep credentials, master keys, sealed values, and encryption material out of
  argv, logs, reports, state manifests (except required encrypted target
  documents themselves), and backup metadata. Use `0600`/`0700` permissions
  and redact errors.
- Do not execute source binaries, source server code, or target server code
  during offline conversion. The fixed source parser and target contract
  decoders are pure Go code; E2E separately runs real binaries.
- Validate policy/ARN/target semantics before writing: preserve explicit
  denies, conditions, principals, standard `arn:aws:*`, and supported extension
  namespace mappings; reject unknown or weakened authorization semantics.
- Enforce the license/release boundary checks in CI: migrator imports only
  allowed public Apache-2.0 target contracts; OpenStor product modules contain
  no migrator imports/binaries/artifacts; release manifests/SBOM/NOTICE include
  applicable licenses.

## 6. Acceptance and verification

### 6.1 Unit and contract tests

The repository must contain table-driven tests for every mapping row and
rejection code: XL2 envelope/header/meta decoding, source signature
recomputation, every metadata key mapping and collision, reserved/wrapped
prefix injection, modern checksum/part/identity/logical-parts/event-hold codec
validation, CRC non-conversion, delete-marker state rejection, inline
key/presence/flags, ordering/null/delete-marker semantics,
PartIndices/compression/encryption checks, bucket/IAM/config/policy/
ARN/notification conversion, target contract round trips, journal state
transitions, path/symlink confinement, backup integrity, and secret redaction.
`migration.TargetFormatVersion` is pinned to `1` by test.
Use fixed fixtures under `testdata/` with preserved AGPL provenance and
license headers.

Target-contract tests run in `openstor/openstor` against its internal
validators and prove that every emitted target document and system object is
accepted by the target server code and that OpenStor cannot accept unsupported
or partially converted state as valid.

### 6.2 Mandatory real-source end-to-end test

A mandatory real-source E2E gate proves the migration against actual pinned
MinIO and OpenStor binaries; synthetic-only tests are insufficient for a
supported source claim. The test is a `linux/amd64` four-node cluster on loop
devices as follows.

**`Dockerfile.test`** is a multi-stage test image:

1. Build stage uses a pinned Go 1.27.5 image (digest pinned) and build args for
   exact 40-hex commit SHAs: `MINIO_REF` (default pinned MinIO main commit),
   `OPENSTOR_REF` (default pinned OpenStor main commit), and the migrator
   source from the build context. It fetches the source at the exact commit
   and builds `minio`, `openstor`, and `migrator` with `CGO_ENABLED=0`,
   `-trimpath`, recorded build metadata (`go version -m`), and no downloaded
   MinIO/OpenStor release binaries. It also builds the test-only driver module
   under `test/e2e/driver` (which carries test-only MinIO/provenance
   dependencies) against the public S3/Admin clients, and copies applicable
   licenses/NOTICE files. These test-only modules and the MinIO source build
   are not production runtime dependencies of the `migrator` binary.
2. Runtime stage uses a pinned minimal Linux image with `util-linux`,
   `e2fsprogs`, `ca-certificates`, and the binaries/scripts under
   `/usr/local/bin` and `/opt/migrator-e2e`. It must not include source trees
   or Go toolchains.

The E2E entrypoint performs:

1. **Loop-device cluster setup.** In a privileged test container (see §6.4),
   create four sparse backing files and four distinct loop devices with ext4
   filesystems, mounted at `/mnt/migrator-e2e/disk1` … `disk4`; verify four
   distinct block devices/mounts and fail clearly if loop setup is unavailable.
   Never fall back to directory-backed disks.
2. **Start MinIO four-node cluster.** Start four MinIO processes, one per
   loop mount. Each process uses its own `--address 127.0.0.1:900N` and the
   same four static endpoints
   `http://127.0.0.1:9001/.../disk1` … `http://127.0.0.1:9004/.../disk4`,
   with distinct PID/log files and shared disposable root credentials. Wait
   until the cluster is healthy through real S3 calls.
3. **Seed and baseline.** Use the test driver against MinIO to create the
   fixture matrix in §6.3, including versioned/suspended objects, delete
   markers, inline/boundary/zero-byte objects, multipart/large objects,
   compression, SSE-C and local SSE-S3 objects, bucket policies/configs,
   Webhook notification, native IAM users/groups/policies/service accounts,
   and supported server config. Record a credential-free baseline manifest of
   buckets, versions, contents/SHA-256, metadata, tags, configs, and
   before-migration authorization allow/deny outcomes. Stop MinIO cleanly,
   sync, and verify no MinIO process remains.
4. **Preflight and conversion.** Record a full source hash manifest; run
   `migrator check` (must exit 0 and leave hashes unchanged); run
   `migrator convert` with state/backup dirs outside the four roots and
   protected secret inputs; assert backup hashes match source and exit 0; run
   `migrator verify`; assert source backup preserved, all data directories
   hashed unchanged, old `.minio.sys` absent, and target `.openstor.sys` and
   OSXL metadata valid.
5. **OpenStor readback.** Start four OpenStor processes on the same four loop
   mounts and same endpoint list/ports (MinIO stopped), with matching
   `OPENSTOR_ROOT_USER`/`OPENSTOR_ROOT_PASSWORD` and local master key. Each
   OpenStor process starts the native management listener with
   `--console-address` and `--console-certs-dir` on a port separate from S3;
   Admin calls and management health checks use that listener. Wait for
   `/openstor/health/ready` and S3 readiness; run `migrator verify` or
   offline checks as applicable. Use the test driver against OpenStor to
   verify every baseline object/version/content/metadata/tag/bucket config,
   SSE-C/local SSE-S3 readback, notification/target state, and before/after
   authorization matrix equivalence. Also verify target deployment ID/drive
   identity and four-drive health through supported Admin/health surfaces.
6. **Mutating target checks on a clone.** Snapshot/restore the converted
   four-disk state to a fresh loop-device mount set (or reuse after stopping
   OpenStor and restoring from the verified converted snapshot), start
   OpenStor, and exercise PutObject, DeleteObject/version delete, healing/read,
   and restart to prove the target remains valid. Mutating tests must never be
   the only validation of the preserved rollback image.
7. **Cleanup.** Stop all processes, unmount filesystems, detach all loop
   devices, remove temporary credentials, and leave only credential-free logs,
   manifests, hashes, and the test report as artifacts.

### 6.3 E2E fixture and verification matrix

> **Modern metadata E2E gap:** the pinned real MinIO source does not emit the
> exact versioned `x-minio-internal-s3-*-v1` / `x-minio-internal-s3-event-hold-v1`
> source keys accepted in §3.4. Their conversion is verified by synthetic
> conversion fixtures and target public-codec tests, not by the real-source
> fixture below. Real-source scenarios that upload checksummed MinIO objects
> (expected rejection of `x-minio-internal-crc`) or inject and round-trip the
> exact versioned state keys against the modern target remain **not verified**
> until executed and recorded; no supported-source claim covers those rows yet.

The mandatory real-source fixture must include at least:

- Buckets: unversioned, versioning-enabled, versioning-suspended; one bucket
  with bucket policy, tags, lifecycle expiration, quota, bucket encryption,
  and Webhook notification; object-lock bucket/object metadata where supported.
- Objects: zero-byte; small inline; inline threshold boundaries; external
  erasure object; large multi-block object; completed multipart object with
  multiple parts; multiple versions with one deleted marker and historical
  delete marker; null version in suspended bucket; object with user metadata,
  tags, content-type/encoding, and special/unicode keys; compressed object
  with empty `PartIndices`; SSE-C object; local SSE-S3 object.
- System state: at least one native IAM user with policy/group/service-account
  mapping and an explicit allow/deny policy matrix; supported server config
  values including a Webhook target; target ARN conversion covering standard
  `arn:aws:*` preservation and `arn:minio:sqs` Webhook conversion.
- Positive validation compares before/after: bucket list, bucket configs,
  ListObjectVersions for every key (including latest type, all version IDs,
  null/suspended histories, delete markers), GetObject/HeadObject by version
  and latest with content SHA-256/size/ETag/metadata/tags, range reads for
  multipart/large objects, SSE-C/SSE-S3 plaintext checks, IAM allow/deny
  matrices, notification/config equality, and target health/disk count.

### 6.4 GitHub Actions resources and workflow design

The workflow targets `ubuntu-latest` (`ubuntu-24.04` class) public-repo
runner resources: 4 vCPU, 16 GB RAM, 14 GB SSD, passwordless `sudo`, Docker
available, and a full VM (not the unprivileged `ubuntu-slim` container runner).
The job must not use the workflow-level `container:` key for loop/mount work;
it builds `Dockerfile.test` and runs it with Docker privileges equivalent to
`--privileged` and explicit cleanup. The workflow preflight checks loop support
with `sudo modprobe loop || true` / `/dev/loop-control` and fails with an
explicit message if loop devices cannot be created; cleanup detaches any
leftover loops and unmounts paths.

Resource budgets are part of the test contract:

- Use sparse loop backing files sized to the fixture (at least 1 GiB each,
  actual allocation bounded by the seed workload) on the runner temp volume;
  keep logical seed data and backups small enough that total actual disk usage
  stays below 8 GiB of the 14 GiB runner SSD. Clean package/module/image build
  caches where safe in the job and verify free space before conversion.
- Run MinIO and OpenStor nodes sequentially, never both clusters concurrently;
  four processes fit in 4 vCPU/16 GB with a conservative Go memory limit.
- Loop devices are created and mounted on the runner VM through the privileged
  test container; nested virtualization is not required. The job must remove
  mounts and detach loops in an `if: always()` cleanup step after container
  exit.
- Pin all GitHub Actions by commit SHA, pin base image digests, pin source
  commits (`test/e2e/sources.json`), and upload only credential-free
  evidence/report artifacts.

The workflow must run the E2E job on pull requests and pushes to `main` (plus
`workflow_dispatch` with optional explicit pinned SHAs), or an equivalent
required status check, so a supported-source claim cannot pass without real
MinIO → migrator → OpenStor evidence.

### 6.5 Negative, fault-injection, and no-write tests

The test suite must include:

- Preflight fixtures for every rejection in §2.2, each asserted to exit with a
  blocker code and leave every source file hash byte-identical.
- Direct `migrator convert` without a prior `check`, missing/extra/duplicate
  drives, mixed deployments/UUIDs, symlinked roots, backup inside source,
  insufficient capacity, changed source between check and commit, and
  pre-existing target `.openstor.sys`.
- Fault injection killing/restarting the migrator before and after each
  journal transition, staged file fsync/rename, system-root swap, and final
  cleanup. Pre-commit failures must leave source hashes identical and recover
  to `ROLLED_BACK`; post-commit-intent failures must recover forward to a
  complete valid target; rollback must be refused after commit intent.
- Post-migration validation must prove failed/partial states are not silently
  bootable as valid data, and must never allow rollback after target boot or
  mutation.
- License/provenance checks: no migrator code/artifacts in Apache-2.0 product
  releases, all applicable licenses/NOTICE/SBOM present in migrator/test
  artifacts, and provenance ledger covers adapted/generated files.

## 7. License, provenance, and release isolation

- The migrator is GNU AGPLv3; every MinIO-derived file, generated fixture, or
  adapted snippet preserves its original copyright/license notice and is listed
  in the repository provenance ledger with source path/commit and modification
  summary. The implementer-exposure record and legal review/sign-off are
  required before a public release or compatibility claim; this specification
  does not assert a legal conclusion.
- OpenStor target packages (`pkg/osxl`, `pkg/migration`, `pkg/s3/checksum`,
  `pkg/bucket/object/lock`) are Apache-2.0 and
  retain their own LICENSE/NOTICE in releases. Distributions that include them
  must include those notices.
- CI must verify one-way boundaries: dependency/import scans, generated-code
  provenance checks, release/SBOM/container content checks, and reverse checks
  that OpenStor server/SDK/CLI/kits artifacts contain no migrator code or
  invocation. Never backport migrator-derived code into an Apache-2.0
  repository without new provenance and legal review.
- No MinIO source/format fixtures are distributed as if they were OpenStor
  code; test-only AGPL fixtures stay in the migrator repository/test image.

## 8. Implementation order and gates

1. **Target contract:** add `pkg/migration` to the OpenStor repository with
   strict encode/decode/validation and system-object encoding, with target
   server tests and one-way boundary checks. No migrator code enters OpenStor.
2. **Source parser and conversion library:** implement the XL2 1.3 strict reader,
   OSXL converter, metadata/key table, policy/IAM/config/bucket mapping, and
   rejection codes with unit/fixture tests.
3. **Transaction and CLI:** implement `check`, `convert`, `verify`, `recover`,
   and `rollback` with backup, journal, staging, recovery, security, and
   fault-injection tests.
4. **Real-source harness:** add `Dockerfile.test`, the test driver, loop-device
   orchestration, and `.github/workflows/e2e.yml`; execute the full four-node
   MinIO → OpenStor matrix and record results, including any unverified cases.
5. **Release/provenance gate:** complete counsel/provenance review, SBOM and
   release-artifact checks, and document supported source/features exactly as
   tested.

A claim that Phase 6 supports a source row is allowed only after the mandatory
real-source E2E for that row passes. Tests not executed are reported as
"not verified", never as passed.
