#!/usr/bin/env bash
# Checks that the broker container can read the signing key while the file on this computer
# stays private. On Linux a container sees the real owner of a mounted file, so a key with
# mode 600 is closed to the broker's user (65534). Docker Desktop may hide this problem.
#
# It uses its own key and volumes, and deletes them at the end. Needs: Docker and Go.
set -euo pipefail
cd "$(dirname "$0")/.."

work=$(mktemp -d)
export KEYS_DIR="$work/keys"
project=agent-mandate-test-keys

fail() { echo "KEY TEST FAILED: $*" >&2; exit 1; }
compose() { docker compose -p "$project" -f deploy/compose/compose.yaml --progress quiet "$@"; }

cleanup() {
  docker rm -f "$project-broker" >/dev/null 2>&1 || true # "down" does not remove it
  compose down --volumes --rmi local >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

# "run" does not open port 8080, so this test can run next to another broker.
start_broker() {
  compose run -d --name "$project-broker" broker >/dev/null || return 1
  for _ in $(seq 50); do
    docker logs "$project-broker" 2>&1 | grep -q "broker listening" && return
    [[ $(docker inspect -f '{{.State.Running}}' "$project-broker") == true ]] || break
    sleep 0.2
  done
  docker logs "$project-broker" >&2
  return 1
}

go build -o "$work" ./scripts/genkey ./scripts/addperson
(cd "$work" && ./genkey && ./addperson dana) >/dev/null
compose build broker

start_broker || fail "the broker cannot start with a private key file"
echo "ok: the broker reads the key"

[[ $(ls -l "$KEYS_DIR/signing.key") == -rw-------* ]] || fail "the key on this computer is not private any more"
echo "ok: the key on this computer is still private"

read_as() { docker run --rm --network none --user "$1" --volumes-from "$project-broker:ro" busybox:1.37 cat /keys/signing.key; }
read_as 65534:65534 >/dev/null || fail "the check itself is broken: the broker's user cannot read the key"
if read_as 1234:1234 >/dev/null 2>&1; then fail "another user can read the broker's copy"; fi
echo "ok: another user cannot read the broker's copy"

# An old copy must not hide a missing key.
docker rm -f "$project-broker" >/dev/null
rm "$KEYS_DIR/signing.key"
if answer=$(start_broker 2>&1); then fail "the broker started without a key"; fi
[[ $answer == *broker-keys* ]] || fail "the broker stopped for another reason: $answer"
echo "ok: without a key the broker does not start"

echo "KEY TEST PASSED"
