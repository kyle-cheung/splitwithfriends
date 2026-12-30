#!/usr/bin/env bash
# Container regression test: the production image must serve from a root-owned
# volume (how Railway mounts /data) while the server itself runs as UID 10001.
#
#   scripts/test-container.sh               # build the image, then test it
#   IMAGE=receiptclub:x scripts/test-container.sh   # test an existing image
set -euo pipefail

cd "$(dirname "$0")/.."

APP_UID=10001
PASSWORD=container-test-password
RUN_ID="receiptclub-test-$$"
LOG_DIR="$(mktemp -d)"

cleanup() {
  docker ps -aq --filter "label=$RUN_ID" | xargs docker rm -f >/dev/null 2>&1 || true
  docker volume ls -q --filter "label=$RUN_ID" | xargs docker volume rm >/dev/null 2>&1 || true
  rm -rf "$LOG_DIR"
}
trap cleanup EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }

assert_eq() { [ "$2" = "$3" ] || fail "$1: expected '$2', got '$3'"; }

# volume-nocopy stops Docker copying the image's /data ownership onto an empty
# volume. Railway does not do that, and it would hide the bug.
mount_arg() { echo "type=volume,src=$1,dst=/data,volume-nocopy"; }

on_volume() { docker run --rm --label "$RUN_ID" --mount "$(mount_arg "$1")" alpine:3.21 sh -c "$2"; }

new_root_volume() {
  docker volume create --label "$RUN_ID" "$1" >/dev/null
  on_volume "$1" 'chown 0:0 /data && chmod 755 /data'
}

# start NAME VOLUME [docker run options...]
start() {
  local name=$1 volume=$2
  shift 2
  docker run -d --label "$RUN_ID" --name "$name" --mount "$(mount_arg "$volume")" \
    -p 127.0.0.1::8080 -e FX_DISABLED=true "$@" "$IMAGE" >/dev/null
  wait_healthy "$name"
}

base_url() { echo "http://$(docker port "$1" 8080/tcp | head -1)"; }

wait_healthy() {
  local _
  for _ in $(seq 1 50); do
    if [ "$(docker inspect -f '{{.State.Running}}' "$1")" != true ]; then
      docker logs "$1" >&2
      fail "$1 exited during startup"
    fi
    if curl -fs -m 2 -o /dev/null "$(base_url "$1")/healthz"; then return; fi
    sleep 0.2
  done
  docker logs "$1" >&2
  fail "$1 never became healthy"
}

# auth NAME signup|login USER -> HTTP status. Both endpoints write a session row.
auth() {
  curl -s -m 10 -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' \
    -d "{\"name\":\"$3\",\"email\":\"$3@example.com\",\"password\":\"$PASSWORD\"}" \
    "$(base_url "$1")/api/v1/auth/$2"
}

# PID 1 must be the server itself (so it receives SIGTERM), running as app.
assert_server_is_app() {
  assert_eq "PID 1 command" "/app/server" \
    "$(docker exec "$1" sh -c 'tr "\0" " " </proc/1/cmdline' | sed 's/ *$//')"
  assert_eq "PID 1 UIDs" "$APP_UID $APP_UID $APP_UID $APP_UID" \
    "$(docker exec "$1" awk '/^Uid:/{print $2,$3,$4,$5}' /proc/1/status)"
  assert_eq "PID 1 GIDs" "$APP_UID $APP_UID $APP_UID $APP_UID" \
    "$(docker exec "$1" awk '/^Gid:/{print $2,$3,$4,$5}' /proc/1/status)"
}

# Header bytes 18-19 are 2 when the database file is in WAL mode.
assert_wal_and_ownership() {
  local foreign writable
  assert_eq "WAL header bytes" "0202" \
    "$(docker exec "$1" sh -c 'od -An -tx1 -j18 -N2 /data/split.db | tr -d " \n"')"
  docker exec "$1" test -e /data/split.db-wal || fail "split.db-wal missing"
  foreign="$(docker exec "$1" find /data ! -user "$APP_UID" ! -name keep.txt)" || fail "ownership scan failed"
  assert_eq "files under /data not owned by app" "" "$foreign"
  writable="$(docker exec "$1" find /data -perm -0002)" || fail "permission scan failed"
  assert_eq "world-writable files" "" "$writable"
}

case_fresh_volume() {
  local c="$RUN_ID-fresh"
  new_root_volume "$c"
  start "$c" "$c"
  assert_server_is_app "$c"
  assert_eq "landing page" 200 "$(curl -s -o /dev/null -w '%{http_code}' "$(base_url "$c")/")"
  assert_eq "signup" 201 "$(auth "$c" signup alice)"
  assert_wal_and_ownership "$c"

  docker stop -t 15 "$c" >/dev/null
  assert_eq "exit code after SIGTERM" 0 "$(docker inspect -f '{{.State.ExitCode}}' "$c")"
  case "$(docker logs "$c" 2>&1)" in *"server stopped cleanly"*) ;; *) fail "no graceful shutdown" ;; esac

  docker start "$c" >/dev/null
  wait_healthy "$c"
  assert_server_is_app "$c"
  assert_eq "login after restart" 200 "$(auth "$c" login alice)"
}

case_populated_volume() {
  local c="$RUN_ID-populated"
  new_root_volume "$c"

  # Seed as root, then SIGKILL so committed rows still live only in the WAL.
  start "$c-seed" "$c" --user 0 --entrypoint /app/server
  assert_eq "seed signup" 201 "$(auth "$c-seed" signup alice)"
  docker kill "$c-seed" >/dev/null
  on_volume "$c" 'echo keep >/data/keep.txt; test -s /data/split.db-wal' || fail "seed left no WAL"
  assert_eq "seeded owner" "0 0 0" "$(on_volume "$c" \
    'stat -c %u /data/split.db /data/split.db-wal /data/split.db-shm' | xargs)"

  start "$c" "$c"
  assert_server_is_app "$c"
  assert_eq "login with seeded user" 200 "$(auth "$c" login alice)"
  assert_eq "signup on populated volume" 201 "$(auth "$c" signup bob)"
  assert_wal_and_ownership "$c"
  assert_eq "unrelated file untouched" "0:0 keep" \
    "$(docker exec "$c" sh -c 'echo "$(stat -c %u:%g /data/keep.txt) $(cat /data/keep.txt)"')"

  docker kill "$c" >/dev/null
  docker start "$c" >/dev/null
  wait_healthy "$c"
  assert_eq "seeded user after restart" 200 "$(auth "$c" login alice)"
  assert_eq "new user after restart" 200 "$(auth "$c" login bob)"
}

# RAILWAY_RUN_UID=0 starts the container as root; the server must still be app.
case_root_override() {
  local c="$RUN_ID-override"
  new_root_volume "$c"
  start "$c" "$c" --user 0
  assert_server_is_app "$c"
}

# expect_refusal VOLUME MESSAGE [docker run options...]
expect_refusal() {
  local volume=$1 message=$2 output status=0
  shift 2
  output="$(docker run --rm --label "$RUN_ID" --mount "$(mount_arg "$volume")" "$@" "$IMAGE" 2>&1)" || status=$?
  [ "$status" -ne 0 ] || fail "expected a non-zero exit with: $*"
  case "$output" in *"$message"*) ;; *) fail "expected '$message', got: $output" ;; esac
}

case_startup_refusals() {
  local c="$RUN_ID-denied"
  new_root_volume "$c"
  expect_refusal "$c" "/data is not writable by UID $APP_UID" --user "$APP_UID"
  expect_refusal "$c" "cannot change ownership of /data" --cap-drop CHOWN
  expect_refusal "$c" "DB_PATH must be an absolute path" -e DB_PATH=
}

if [ -z "${IMAGE:-}" ]; then
  IMAGE="receiptclub:container-test"
  docker build -q -t "$IMAGE" . >/dev/null
fi
docker image inspect alpine:3.21 >/dev/null 2>&1 || docker pull -q alpine:3.21 >/dev/null

# Each case has its own volume and containers, so they run in parallel.
CASES="fresh_volume populated_volume root_override startup_refusals"
pids=""
for name in $CASES; do
  ( trap - EXIT; "case_$name" ) >"$LOG_DIR/$name" 2>&1 &
  pids="$pids $!"
done

failed=0
set -- $pids
for name in $CASES; do
  if wait "$1"; then echo "ok   $name"; else
    failed=1
    echo "FAIL $name"
    sed 's/^/     /' "$LOG_DIR/$name"
  fi
  shift
done
exit "$failed"
