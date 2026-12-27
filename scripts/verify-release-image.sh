#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Verify the published immutable image index, labels, files, and CLI behavior.
set -euo pipefail

if [ "$#" -lt 4 ] || [ "$#" -gt 5 ]; then
  echo 'Usage: verify-release-image.sh IMAGE@sha256:DIGEST RELEASE_TAG SOURCE_SHA SOURCE_URL [IMAGE_CONTEXT]' >&2
  exit 1
fi
image="$1"
tag="$2"
source_sha="$3"
source_url="$4"
context="${5:-.}"

if [[ ! "$image" =~ ^[^[:space:]@]+@sha256:[a-f0-9]{64}$ ]] || \
   [[ ! "$source_sha" =~ ^[a-f0-9]{40}$ ]]; then
  echo 'Require an immutable image digest and a full source commit SHA.' >&2
  exit 1
fi
python3 - "$tag" <<'PY'
import datetime
import re
import sys
tag = sys.argv[1]
if not re.fullmatch(r'RELEASE\.[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}-[0-9]{2}-[0-9]{2}Z', tag):
    raise SystemExit('Invalid timestamp release tag')
datetime.datetime.strptime(tag, 'RELEASE.%Y-%m-%dT%H-%M-%SZ')
PY

for required in "dist/migrator-linux-amd64" LICENSE NOTICE; do
  if [ ! -s "$context/$required" ]; then
    echo "Missing verified image context input: $context/$required" >&2
    exit 1
  fi
done

temporary="$(mktemp -d)"
container=''
cleanup() {
  if [ -n "$container" ]; then
    docker rm -f "$container" >/dev/null 2>&1 || true
  fi
  rm -rf "$temporary"
}
trap cleanup EXIT

docker buildx imagetools inspect "$image" --raw > "$temporary/index.json"
python3 - "$temporary/index.json" <<'PY'
import json
import sys
with open(sys.argv[1], encoding='utf-8') as data:
    index = json.load(data)
platforms = []
for manifest in index.get('manifests', []):
    if manifest.get('annotations', {}).get('vnd.docker.reference.type') == 'attestation-manifest':
        continue
    platform = manifest.get('platform', {})
    platforms.append((platform.get('os'), platform.get('architecture')))
if sorted(platforms) != [('linux', 'amd64'), ('linux', 'arm64')]:
    raise SystemExit('Image index must contain exactly linux/amd64 and linux/arm64')
PY

docker pull --platform linux/amd64 "$image"
label() {
  docker image inspect "$image" --format "{{ index .Config.Labels \"$1\" }}"
}
test "$(label org.opencontainers.image.title)" = "OpenStor Migrator"
test "$(label org.opencontainers.image.source)" = "$source_url"
test "$(label org.opencontainers.image.version)" = "$tag"
test "$(label org.opencontainers.image.revision)" = "$source_sha"
test "$(label org.opencontainers.image.licenses)" = "AGPL-3.0-only"
test "$(docker image inspect "$image" --format '{{json .Config.Entrypoint}}')" = '["/usr/bin/migrator"]'
test "$(docker run --rm --platform linux/amd64 "$image" --version)" = "migrator $tag"
docker run --rm --platform linux/amd64 "$image" --help >/dev/null

container="$(docker create --platform linux/amd64 "$image")"
docker cp "$container:/usr/bin/migrator" "$temporary/migrator"
cmp "$temporary/migrator" "$context/dist/migrator-linux-amd64"
for license in LICENSE NOTICE; do
  docker cp "$container:/licenses/$license" "$temporary/$license"
  cmp "$temporary/$license" "$context/$license"
done
echo "Verified $image for $tag ($source_sha)"
