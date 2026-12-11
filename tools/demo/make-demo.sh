#!/usr/bin/env bash
# Rebuilds docs/demo.gif from the app as it is in this repository.
# Builds the app, starts it with empty data on a spare port, records the demo, makes the GIF, stops the app.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
port="${PORT:-8449}"
work="$(mktemp -d)"
server=""
cleanup() {
  [ -n "$server" ] && kill "$server" 2>/dev/null || true
  rm -rf "$work"
}
trap cleanup EXIT

echo "Building the app..."
(cd "$root" && go build -o "$work/home-clipboard" .)

echo "Starting it on port $port with empty data..."
"$work/home-clipboard" -data "$work/data" -port "$port" > "$work/server.log" 2>&1 &
server=$!
pin=""
for _ in $(seq 50); do
  pin="$(grep -o 'Your PIN: [0-9]*' "$work/server.log" | grep -o '[0-9]*$' || true)"
  [ -n "$pin" ] && break
  sleep 0.2
done
if [ -z "$pin" ]; then
  echo "The app didn't start:" >&2
  cat "$work/server.log" >&2
  exit 1
fi

echo "Recording..."
(cd "$here" && BASE="https://localhost:$port" node record.js "$pin" "$work/frames")

echo "Making the GIF..."
python3 "$here/compose.py" "$work/frames" "$root/docs/demo.gif" "$here/files/IMG_2041.png"
