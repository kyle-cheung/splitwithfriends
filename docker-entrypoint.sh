#!/bin/sh
# Railway mounts volumes as root when the container starts, hiding the ownership
# set in the image. As root, give app the database directory and SQLite files,
# then drop privileges. exec keeps the server as PID 1 so it receives SIGTERM.
set -eu

fail() {
  echo "docker-entrypoint: $*" >&2
  exit 1
}

# DB_PATH may be a SQLite URI such as file:/data/split.db?_pragma=...
db_file="${DB_PATH:-}"
db_file="${db_file%%\?*}"
db_file="${db_file#file:}"
# Anything else would resolve under /app, which is lost on every deploy.
case "$db_file" in
  /*) ;;
  *) fail "DB_PATH must be an absolute path on the volume, got '${DB_PATH:-}'" ;;
esac
db_dir="$(dirname "$db_file")"

as_app=""
if [ "$(id -u)" = 0 ]; then
  as_app="su-exec app"
  mkdir -p "$db_dir" || fail "cannot create $db_dir"
  # -h: never follow a symlink out of the volume while running as root.
  chown -h app:app "$db_dir" || fail "cannot change ownership of $db_dir"
  for file in "$db_file" "$db_file-wal" "$db_file-shm" "$db_file-journal"; do
    [ -e "$file" ] || continue
    chown -h app:app "$file" || fail "cannot change ownership of $file"
  done
fi

for path in "$db_dir" "$db_file" "$db_file-wal" "$db_file-shm" "$db_file-journal"; do
  [ -e "$path" ] || continue
  $as_app test -w "$path" ||
    fail "$path is not writable by UID $($as_app id -u) (owner and mode: $(stat -c '%u:%g %a' "$path"))"
done

exec $as_app "$@"
