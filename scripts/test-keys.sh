#!/usr/bin/env bash
# Checks that only the authority container gets the signing key, and that it can read it while the file on this computer
# stays private. On Linux a container sees the real owner of a mounted file, so a key with
# mode 600 is closed to the authority's user (65534). Docker Desktop may hide this problem.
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
  docker rm -f "$project-authority" >/dev/null 2>&1 || true # "down" does not remove it
  compose down --volumes --rmi local >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

# "run" does not open port 8081, so this test can run next to another authority.
start_authority() {
  compose run -d --name "$project-authority" authority >/dev/null || return 1
  for _ in $(seq 50); do
    docker logs "$project-authority" 2>&1 | grep -q "authority listening" && return
    [[ $(docker inspect -f '{{.State.Running}}' "$project-authority") == true ]] || break
    sleep 0.2
  done
  docker logs "$project-authority" >&2
  return 1
}

go build -o "$work" ./scripts/genkey ./scripts/addperson
(cd "$work" && ./genkey && ./addperson dana) >/dev/null
compose build authority

start_authority || fail "the authority cannot start with a private key file"
echo "ok: the authority reads the key"

[[ $(ls -l "$KEYS_DIR/signing.key") == -rw-------* ]] || fail "the key on this computer is not private any more"
echo "ok: the key on this computer is still private"

read_as() { docker run --rm --network none --user "$1" --volumes-from "$project-authority:ro" busybox:1.37 cat /keys/signing.key; }
read_as 65534:65534 >/dev/null || fail "the check itself is broken: the authority's user cannot read the key"
if read_as 1234:1234 >/dev/null 2>&1; then fail "another user can read the authority's copy"; fi
echo "ok: another user cannot read the authority's copy"

# Before the split, the broker's volume held the signing key and the list of people. They must not stay there.
# "create" makes the volume without running anything.
compose create broker-keys >/dev/null
in_broker_keys() { docker run --rm --network none -v "${project}_broker-keys:/keys" busybox:1.37 sh -c "$1"; }
in_broker_keys "echo old >/keys/signing.key; echo old >/keys/people.json"
compose run --rm broker-keys >/dev/null || fail "the public key was not copied"
[[ $(in_broker_keys "ls /keys") == signing.pub ]] || fail "the broker has more than the public key: $(in_broker_keys "ls /keys")"
echo "ok: the broker gets only the public key, and an old signing key is deleted"

# An old copy must not hide a missing key.
docker rm -f "$project-authority" >/dev/null
rm "$KEYS_DIR/signing.key"
if answer=$(start_authority 2>&1); then fail "the authority started without a key"; fi
[[ $answer == *authority-keys* ]] || fail "the authority stopped for another reason: $answer"
echo "ok: without a key the authority does not start"

rm "$KEYS_DIR/signing.pub"
if compose run --rm broker-keys >/dev/null 2>&1; then fail "the broker would start without the public key"; fi
echo "ok: without the public key the broker does not start"

echo "KEY TEST PASSED"
