#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"

violations=$(grep -R --include='*.go' -n 'github.com/openstor/openstor/' internal cmd main.go | grep -vE 'github.com/openstor/openstor/pkg/(osxl|migration|s3/checksum|bucket/object/lock)([^a-zA-Z0-9]|$)' || true)
if [ -n "$violations" ]; then
  echo "boundary violation: non-contract OpenStor import" >&2
  echo "$violations" >&2
  exit 1
fi

if grep -R --include='*.go' -n 'github.com/openstor/openstor/internal' internal cmd main.go; then
  echo "boundary violation: internal OpenStor import" >&2
  exit 1
fi

if grep -nE 'github\.com/(minio|soulteary)/' go.mod; then
  echo "boundary violation: legacy/minio dependency in root module" >&2
  exit 1
fi

for f in LICENSE NOTICE docs/provenance.md docs/specs/2026-12-25-openstor-migrator-spec.md test/e2e/sources.json; do
  [ -e "$f" ] || { echo "missing required file: $f" >&2; exit 1; }
done

echo "boundary checks: OK"
