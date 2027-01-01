#!/usr/bin/env bash
# Real-source MinIO -> migrator -> OpenStor E2E test on four loop devices.
set -euo pipefail

if [ -n "${E2E_WORK_DIR:-}" ]; then
  WORK_DIR="$E2E_WORK_DIR"
  mkdir -p "$WORK_DIR"
  WORK_DIR="$(cd "$WORK_DIR" && pwd)"
elif [ -d /work ] && [ -w /work ]; then
  WORK_DIR="/work"
else
  WORK_DIR="/tmp/migrator-e2e-work"
  mkdir -p "$WORK_DIR"
fi
MNT_BASE="/mnt"
MOUNT_ROOT="/mnt/migrator-e2e"
BACKING_DIR="$WORK_DIR/backing"
SNAPSHOT_DIR="$WORK_DIR/converted-snapshot"
STATE_DIR="$WORK_DIR/state"
BACKUP_DIR="$WORK_DIR/backup"
REPORT_DIR="$WORK_DIR/artifacts"
SECRET_DIR="$WORK_DIR/secrets"
CERT_DIR="$WORK_DIR/certs"
LOG_DIR="$WORK_DIR/logs"
PID_DIR="$WORK_DIR/pids"

ROOT_USER="${E2E_ROOT_USER:-e2euser}"
ROOT_PASSWORD="${E2E_ROOT_PASSWORD:-e2epassword123}"
MASTER_KEY_ID="e2e-master-key"
MASTER_KEY_HEX="6368616e676520746869732070617373776f726420746f206120736563726574"
MASTER_KEY_B64="Y2hhbmdlIHRoaXMgcGFzc3dvcmQgdG8gYSBzZWNyZXQ="
WEBHOOK_PORT="${E2E_WEBHOOK_PORT:-18080}"
WEBHOOK_ADDR="127.0.0.1:$WEBHOOK_PORT"

detect_cert_host() {
  local host=""
  if [ -f /.dockerenv ] || [ -f /run/.containerenv ] || [ -n "${KUBERNETES_SERVICE_HOST:-}" ]; then
    host="$(ip -4 -o addr show scope global 2>/dev/null | awk '{split($4, a, "/"); print a[1]; exit}')"
    if [ -z "$host" ] || [[ "$host" == 127.* ]]; then
      echo "unable to determine a non-loopback container IPv4 address" >&2
      return 1
    fi
  else
    host="127.0.0.1"
  fi
  printf '%s' "$host"
}
CERT_HOST="${E2E_CERT_HOST:-$(detect_cert_host)}"

PIDS=()
LOOPS=()

cleanup() {
  local rc=$?
  set +e
  if [ "$rc" -ne 0 ] && [ -d "$LOG_DIR" ] && [ -d "$REPORT_DIR" ]; then
    mkdir -p "$REPORT_DIR/logs"
    for f in "$LOG_DIR"/*; do
      [ -f "$f" ] || continue
      base=$(basename "$f")
      sed -e "s|$ROOT_PASSWORD|<redacted>|g" \
        -e "s|$MASTER_KEY_HEX|<redacted>|g" \
        -e "s|$MASTER_KEY_B64|<redacted>|g" "$f" > "$REPORT_DIR/logs/$base"
    done
    for f in "$REPORT_DIR"/logs/*; do
      echo "=== $(basename "$f") ===" >&2
      tail -n 120 "$f" >&2
    done
    chmod -R a+rX "$REPORT_DIR" 2>/dev/null || true
  fi
  for pid in "${PIDS[@]:-}"; do
    [ -n "$pid" ] && kill "$pid" 2>/dev/null
  done
  for pid in "${PIDS[@]:-}"; do
    [ -n "$pid" ] && wait "$pid" 2>/dev/null
  done
  for d in 1 2 3 4; do
    mountpoint -q "$MOUNT_ROOT/disk$d" 2>/dev/null && umount "$MOUNT_ROOT/disk$d"
  done
  for loop in "${LOOPS[@]:-}"; do
    [ -n "$loop" ] && losetup -d "$loop" 2>/dev/null
  done
  rm -rf "$SECRET_DIR"
}
trap cleanup EXIT

log() { printf '[e2e] %s\n' "$*"; }
fail() { printf '[e2e] ERROR: %s\n' "$*" >&2; exit 1; }

wait_http() {
  local url=$1
  local attempts=${2:-90}
  local pid_file=${3:-}
  local i=0
  while [ "$i" -lt "$attempts" ]; do
    if curl -fsS --cacert "$CERT_DIR/public.crt" "$url" >/dev/null 2>&1; then
      return 0
    fi
    if [ -n "$pid_file" ] && [ -f "$pid_file" ] && ! kill -0 "$(cat "$pid_file" 2>/dev/null)" 2>/dev/null; then
      return 2
    fi
    i=$((i + 1))
    sleep 1
  done
  return 1
}

wait_plain_http() {
  local url=$1
  local attempts=${2:-50}
  local i=0
  while [ "$i" -lt "$attempts" ]; do
    if curl -fsS "$url" >/dev/null 2>&1; then
      return 0
    fi
    i=$((i + 1))
    sleep 0.1
  done
  return 1
}

prepare_workdir() {
  rm -rf "$BACKING_DIR" "$SNAPSHOT_DIR" "$STATE_DIR" "$BACKUP_DIR" "$REPORT_DIR" "$SECRET_DIR" "$CERT_DIR" "$LOG_DIR" "$PID_DIR" "$MOUNT_ROOT"
  mkdir -p "$BACKING_DIR" "$SNAPSHOT_DIR" "$STATE_DIR" "$BACKUP_DIR" "$REPORT_DIR" "$SECRET_DIR" "$CERT_DIR/CAs" "$LOG_DIR" "$PID_DIR" "$MOUNT_ROOT"
  chmod 0700 "$SECRET_DIR"
  cat > "$SECRET_DIR/masterkey" <<KEY
$MASTER_KEY_ID:$MASTER_KEY_HEX
KEY
  printf '%s:%s\n' "$ROOT_USER" "$ROOT_PASSWORD" > "$SECRET_DIR/sourcecreds"
  printf '%s:%s\n' "$ROOT_USER" "$ROOT_PASSWORD" > "$SECRET_DIR/targetcreds"
  chmod 0600 "$SECRET_DIR/masterkey" "$SECRET_DIR/sourcecreds" "$SECRET_DIR/targetcreds"
}

setup_tls() {
  local san="IP:$CERT_HOST"
  if [ "$CERT_HOST" != "127.0.0.1" ]; then
    san="$san,IP:127.0.0.1"
  fi
  openssl req -x509 -newkey rsa:2048 -nodes \
    -keyout "$CERT_DIR/private.key" -out "$CERT_DIR/public.crt" \
    -days 2 -subj "/CN=$CERT_HOST" \
    -addext "subjectAltName=$san" >/dev/null 2>&1
  cp "$CERT_DIR/public.crt" "$CERT_DIR/CAs/public.crt"
  chmod 0644 "$CERT_DIR/public.crt" "$CERT_DIR/CAs/public.crt"
  chmod 0600 "$CERT_DIR/private.key"
}

setup_loop_devices() {
  log "creating four loop devices and ext4 filesystems"
  for i in 1 2 3 4; do
    img="$BACKING_DIR/disk$i.img"
    truncate -s 1G "$img"
    loop=$(losetup --find --show "$img")
    LOOPS+=("$loop")
    mkfs.ext4 -q -F "$loop"
    mkdir -p "$MOUNT_ROOT/disk$i"
    mount -o noatime "$loop" "$MOUNT_ROOT/disk$i"
  done
  devs=""
  for i in 1 2 3 4; do
    dev=$(stat -c '%d' "$MOUNT_ROOT/disk$i")
    for other in $devs; do
      [ "$dev" != "$other" ] || fail "loop mounts do not have distinct backing devices"
    done
    devs="$devs $dev"
  done
  log "four distinct loop mounts ready at $MOUNT_ROOT/disk1..4"
}

start_webhook() {
  driver webserver "$WEBHOOK_ADDR" > "$LOG_DIR/webhook.log" 2>&1 &
  wp=$!
  PIDS+=("$wp")
  echo "$wp" > "$PID_DIR/webhook.pid"
  wait_plain_http "http://$WEBHOOK_ADDR/health" || fail "webhook receiver did not start"
}

start_minio_node() {
  local n=$1
  local append=${2:-no}
  local port=$((9000 + n))
  local console=$((9100 + n))
  MINIO_CI_CD=1 \
  MINIO_ROOT_USER="$ROOT_USER" \
  MINIO_ROOT_PASSWORD="$ROOT_PASSWORD" \
  MINIO_KMS_SECRET_KEY="$MASTER_KEY_ID:$MASTER_KEY_B64" \
  MINIO_UPDATE=off \
    minio server --certs-dir "$CERT_DIR" \
      --address "$CERT_HOST:$port" --console-address "$CERT_HOST:$console" \
      "https://$CERT_HOST:9001$MOUNT_ROOT/disk1" \
      "https://$CERT_HOST:9002$MOUNT_ROOT/disk2" \
      "https://$CERT_HOST:9003$MOUNT_ROOT/disk3" \
      "https://$CERT_HOST:9004$MOUNT_ROOT/disk4" \
      > "$LOG_DIR/minio-node$n.log" 2>&1 &
  local pid=$!
  PIDS+=("$pid")
  echo "$pid" > "$PID_DIR/minio-$n.pid"
}

start_minio_cluster() {
  local first=$1
  local last=$2
  for n in $(seq "$first" "$last"); do
    start_minio_node "$n"
  done
}

start_openstor_node() {
  local n=$1
  local port=$((9000 + n))
  local console=$((9100 + n))
  OPENSTOR_ROOT_USER="$ROOT_USER" \
  OPENSTOR_ROOT_PASSWORD="$ROOT_PASSWORD" \
  OPENSTOR_KMS_MASTER_KEY="$MASTER_KEY_ID:$MASTER_KEY_HEX" \
    openstor server --quiet --certs-dir "$CERT_DIR" \
      --address "$CERT_HOST:$port" \
      --console-address "$CERT_HOST:$console" \
      --console-certs-dir "$CERT_DIR" \
      "https://$CERT_HOST:9001$MOUNT_ROOT/disk1" \
      "https://$CERT_HOST:9002$MOUNT_ROOT/disk2" \
      "https://$CERT_HOST:9003$MOUNT_ROOT/disk3" \
      "https://$CERT_HOST:9004$MOUNT_ROOT/disk4" \
      > "$LOG_DIR/openstor-node$n.log" 2>&1 &
  local pid=$!
  PIDS+=("$pid")
  echo "$pid" > "$PID_DIR/openstor-$n.pid"
}

start_openstor_cluster() {
  local first=$1
  local last=$2
  for n in $(seq "$first" "$last"); do
    start_openstor_node "$n"
  done
}

wait_node_ready() {
  local cluster=$1
  local n=$2
  local port=$((9000 + n))
  local path="/openstor/health/ready"
  if [ "$cluster" = "minio" ]; then
    path="/minio/health/ready"
  fi
  local pid_file="$PID_DIR/$cluster-$n.pid"
  local rc=0
  wait_http "https://$CERT_HOST:$port$path" 90 "$pid_file" || rc=$?
  if [ "$rc" -eq 2 ]; then
    fail "$cluster node $n process exited before becoming ready (see $LOG_DIR/$cluster-node$n.log)"
  fi
  if [ "$rc" -ne 0 ]; then
    fail "$cluster node $n did not become ready"
  fi
}

wait_cluster_ready() {
  local cluster=$1
  for n in 1 2 3 4; do
    wait_node_ready "$cluster" "$n"
  done
}

rolling_restart_node() {
  local cluster=$1
  local n=$2
  local f="$PID_DIR/$cluster-$n.pid"
  if [ -f "$f" ]; then
    pid=$(cat "$f")
    if kill -0 "$pid" 2>/dev/null; then
      kill "$pid" 2>/dev/null || true
      tail --pid="$pid" -f /dev/null 2>/dev/null || true
    fi
  fi
  if [ "$cluster" = "minio" ]; then
    start_minio_node "$n"
  else
    start_openstor_node "$n"
  fi
  wait_node_ready "$cluster" "$n"
}

rolling_restart_cluster() {
  local cluster=$1
  for n in 4 3 2 1; do
    rolling_restart_node "$cluster" "$n"
  done
  sleep 20
}

stop_pids() {
  local file_prefix=$1
  local pids=()
  for f in "$PID_DIR/$file_prefix"*.pid; do
    [ -e "$f" ] || continue
    pid=$(cat "$f")
    if kill -0 "$pid" 2>/dev/null; then
      kill "$pid" 2>/dev/null || true
      pids+=("$pid")
    fi
  done
  for pid in "${pids[@]:-}"; do
    tail --pid="$pid" -f /dev/null 2>/dev/null || true
  done
  rm -f "$PID_DIR/$file_prefix"*.pid
}

hash_drive_tree() {
  local root=$1
  find "$root" -type f -printf '%P\0' | sort -z | while IFS= read -r -d '' rel; do
    printf '%s  %s\n' "$(sha256sum "$root/$rel" | cut -d' ' -f1)" "$rel"
  done
}

snapshot_hashes() {
  local label=$1
  local out="$REPORT_DIR/$label.sha256"
  : > "$out"
  for i in 1 2 3 4; do
    printf 'drive-%d\n' "$i" >> "$out"
    hash_drive_tree "$MOUNT_ROOT/disk$i" >> "$out"
  done
}

assert_hashes_equal() {
  local before=$1
  local after=$2
  if ! cmp -s "$before" "$after"; then
    diff -u "$before" "$after" | head -60 || true
    fail "source hashes changed unexpectedly"
  fi
}

assert_no_minio_root() {
  for i in 1 2 3 4; do
    [ ! -e "$MOUNT_ROOT/disk$i/.minio.sys" ] || fail ".minio.sys still exists on disk$i"
    [ -d "$MOUNT_ROOT/disk$i/.openstor.sys" ] || fail ".openstor.sys missing on disk$i"
  done
}

run_driver() {
  local kind=$1
  shift
  local admin_endpoint=""
  if [ "$kind" = "openstor" ]; then
    admin_endpoint="$CERT_HOST:9101"
  fi
  E2E_CACERT="$CERT_DIR/public.crt" \
  E2E_ROOT_USER="$ROOT_USER" \
  E2E_ROOT_PASSWORD="$ROOT_PASSWORD" \
  E2E_ADMIN_KIND="$kind" \
  E2E_ADMIN_ENDPOINT="$admin_endpoint" \
  E2E_PARTITION="$kind" \
  E2E_WEBHOOK_URL="http://$WEBHOOK_ADDR/hook" \
    driver "$@"
}

main() {
  log "starting real-source E2E in $WORK_DIR"
  prepare_workdir
  cp /opt/migrator-e2e/buildinfo/*.buildinfo "$REPORT_DIR/"
  cp /opt/migrator-e2e/licenses/* "$REPORT_DIR/"
  cp /opt/migrator-e2e/sources.json "$REPORT_DIR/sources.json"
  migrator --version > "$REPORT_DIR/migrator.version"
  openstor --version > "$REPORT_DIR/openstor.version" 2>/dev/null || true
  driver --version > "$REPORT_DIR/driver.version" 2>/dev/null || true
  start_webhook
  setup_tls
  setup_loop_devices

  log "starting MinIO cluster and configuring server config"
  start_minio_cluster 1 4
  wait_cluster_ready minio
  rolling_restart_cluster minio
  wait_cluster_ready minio
  run_driver minio wait "https://$CERT_HOST:9001"
  run_driver minio configure "https://$CERT_HOST:9001"
  rolling_restart_cluster minio
  wait_cluster_ready minio
  run_driver minio wait "https://$CERT_HOST:9001"
  run_driver minio info "https://$CERT_HOST:9001" > "$REPORT_DIR/source-cluster-info.txt"

  log "seeding MinIO fixture matrix"
  run_driver minio seed "https://$CERT_HOST:9001"
  E2E_CACERT="$CERT_DIR/public.crt" E2E_ROOT_USER="$ROOT_USER" E2E_ROOT_PASSWORD="$ROOT_PASSWORD" \
    E2E_ADMIN_KIND=minio E2E_PARTITION=minio E2E_WEBHOOK_URL="http://$WEBHOOK_ADDR/hook" \
    driver verify "https://$CERT_HOST:9001" > "$REPORT_DIR/source-driver-verify.log"
  sleep 10
  stop_pids minio-
  for i in 1 2 3 4; do
    rm -rf "$MOUNT_ROOT/disk$i/.minio.sys/tmp"
  done

  log "recording source hashes and running read-only preflight"
  snapshot_hashes source-before
  roots=(--source-root "$MOUNT_ROOT/disk1" --source-root "$MOUNT_ROOT/disk2" --source-root "$MOUNT_ROOT/disk3" --source-root "$MOUNT_ROOT/disk4")
  migrator check "${roots[@]}" \
    --master-key-file "$SECRET_DIR/masterkey" \
    --source-credentials-file "$SECRET_DIR/sourcecreds" \
    --target-root-credentials-file "$SECRET_DIR/targetcreds" \
    > "$REPORT_DIR/migrator-check.log" 2>&1
  snapshot_hashes source-after-check
  assert_hashes_equal "$REPORT_DIR/source-before.sha256" "$REPORT_DIR/source-after-check.sha256"

  log "converting deployment with source-preserving backup and journal"
  migrator convert "${roots[@]}" \
    --state-dir "$STATE_DIR" --backup-dir "$BACKUP_DIR" \
    --master-key-file "$SECRET_DIR/masterkey" \
    --source-credentials-file "$SECRET_DIR/sourcecreds" \
    --target-root-credentials-file "$SECRET_DIR/targetcreds" \
    > "$REPORT_DIR/migrator-convert.log" 2>&1
  migrator verify --state-dir "$STATE_DIR" > "$REPORT_DIR/migrator-verify.log" 2>&1
  assert_no_minio_root
  [ -f "$STATE_DIR/backup-manifest.json" ] || fail "backup manifest missing"
  [ "$(stat -c '%a' "$STATE_DIR/journal.json")" = "600" ] || fail "journal permissions are not 0600"
  cp "$STATE_DIR/journal.json" "$REPORT_DIR/journal.json"
  cp "$STATE_DIR/backup-manifest.json" "$REPORT_DIR/backup-manifest.json"
  cp "$STATE_DIR/manifest.json" "$REPORT_DIR/migration-manifest.json"

  log "starting OpenStor on migrated loop devices and verifying readback"
  start_openstor_cluster 1 4
  wait_cluster_ready openstor
  rolling_restart_cluster openstor
  wait_cluster_ready openstor
  run_driver openstor wait "https://$CERT_HOST:9001"
  E2E_CACERT="$CERT_DIR/public.crt" E2E_ROOT_USER="$ROOT_USER" E2E_ROOT_PASSWORD="$ROOT_PASSWORD" \
    E2E_ADMIN_KIND=openstor E2E_ADMIN_ENDPOINT="$CERT_HOST:9101" E2E_PARTITION=openstor E2E_WEBHOOK_URL="http://$WEBHOOK_ADDR/hook" \
    driver info "https://$CERT_HOST:9001" > "$REPORT_DIR/target-cluster-info.txt"
  E2E_CACERT="$CERT_DIR/public.crt" E2E_ROOT_USER="$ROOT_USER" E2E_ROOT_PASSWORD="$ROOT_PASSWORD" \
    E2E_ADMIN_KIND=openstor E2E_ADMIN_ENDPOINT="$CERT_HOST:9101" E2E_PARTITION=openstor E2E_HEALTH_CHECK=1 \
    E2E_WEBHOOK_URL="http://$WEBHOOK_ADDR/hook" \
    driver verify "https://$CERT_HOST:9001" > "$REPORT_DIR/target-driver-verify.log"

  log "snapshotting converted state and exercising mutating target checks"
  stop_pids openstor-
  for i in 1 2 3 4; do
    mkdir -p "$SNAPSHOT_DIR/disk$i"
    cp -a "$MOUNT_ROOT/disk$i/." "$SNAPSHOT_DIR/disk$i/"
  done
  start_openstor_cluster 1 4
  wait_cluster_ready openstor
  rolling_restart_cluster openstor
  wait_cluster_ready openstor
  run_driver openstor wait "https://$CERT_HOST:9001"
  E2E_CACERT="$CERT_DIR/public.crt" E2E_ROOT_USER="$ROOT_USER" E2E_ROOT_PASSWORD="$ROOT_PASSWORD" \
    E2E_WEBHOOK_URL="http://$WEBHOOK_ADDR/hook" \
    driver mutate "https://$CERT_HOST:9001" > "$REPORT_DIR/target-mutate.log"
  stop_pids openstor-
  start_openstor_cluster 1 4
  wait_cluster_ready openstor
  rolling_restart_cluster openstor
  wait_cluster_ready openstor
  run_driver openstor wait "https://$CERT_HOST:9001"
  E2E_CACERT="$CERT_DIR/public.crt" E2E_ROOT_USER="$ROOT_USER" E2E_ROOT_PASSWORD="$ROOT_PASSWORD" \
    E2E_ADMIN_KIND=openstor E2E_ADMIN_ENDPOINT="$CERT_HOST:9101" E2E_PARTITION=openstor E2E_HEALTH_CHECK=1 \
    E2E_WEBHOOK_URL="http://$WEBHOOK_ADDR/hook" \
    driver verify "https://$CERT_HOST:9001" > "$REPORT_DIR/target-restart-verify.log"
  stop_pids openstor-

  cat > "$REPORT_DIR/summary.txt" <<SUMMARY
result=passed
source_commit=7aac2a2c5b7c882e68c1ce017d8256be2feea27f
target_commit=af5fee1bfe6a4005809823a7ca8cc225a610ba8f
topology=4-node-4-loop-device
checks=check,convert,verify,target-readback,notification,iam,quota,object-lock,mutation,restart
SUMMARY
  chmod -R a+rX "$REPORT_DIR"
  log "real-source E2E passed"
  log "artifacts written under $REPORT_DIR"
  cleanup
  trap - EXIT
}

main "$@"
