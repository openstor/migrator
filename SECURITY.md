# Security Policy

[Documentation index](docs/README.md)

## Reporting

Report suspected vulnerabilities privately through GitHub Security Advisories for `openstor/migrator`. Include the affected commit, source/target topology, a synthetic reproduction, and the observed impact. Do not include production credentials, private keys, or customer data.

## Migration threat model

The migrator handles untrusted source drives, metadata, configuration, IAM state, and potentially sealed encryption material. Security-sensitive defects include:

- Writes to source data before full validation or on unsupported input.
- Silent downgrade of encryption, authorization, retention, or version semantics.
- Accepted reserved or wrapped metadata prefixes that inject internal behavior.
- Secret leakage through manifests, logs, command output, or loose file permissions.
- Path traversal, symlink escape, or writes outside approved target roots.
- Rollback after target boot or mutation, or lost source data after a failed run.
- Failure to preserve the one-way Apache-2.0/AGPL-3.0 repository and release boundary.

The initial supported matrix has local loop-device E2E evidence, but no released version is approved for production migration.

## Supported versions

No released version is supported yet. Security fixes will land on `main` before any tagged release. Canary container images track `main` and are not stable releases. Do not treat a development checkout or canary image as a stable release.
