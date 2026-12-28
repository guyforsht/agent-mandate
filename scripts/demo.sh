#!/usr/bin/env bash
# Shows the whole project from start to finish: one mandate works at two companies, and one
# revoke stops it at both, even after a restart. In between, an action that needs dana's approval
# waits until she answers, and company-a sees that someone attacked it. It stops with an error if any step gives a different answer than expected.
#
# It uses its own key, secret and database, and deletes them at the end.
# Needs: Docker, Go, curl and jq. Ports 8080 and 8081 must be free.
set -euo pipefail
cd "$(dirname "$0")/.."

broker=http://localhost:8080    # for agents and companies
authority=http://localhost:8081 # for dana
work=$(mktemp -d)
export KEYS_DIR="$work/keys"

fail() { echo "DEMO FAILED: $*" >&2; exit 1; }
step() { printf '\n== %s\n' "$*"; }
compose() { docker compose -p agent-mandate-demo -f deploy/compose/compose.yaml --progress quiet "$@"; }

cleanup() {
  compose down --volumes --rmi local >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

start() {
  compose up -d "$@"
  for _ in $(seq 50); do
    curl -s -m 1 "$broker/hello" >/dev/null && curl -s -m 1 "$authority/hello" >/dev/null && return
    sleep 0.2
  done
  compose logs broker authority >&2
  fail "the broker or the authority did not start"
}

# ask COMPANY ACTION STATUS TEXT [DETAILS]: the agent asks the broker for an action. The answer must
# have this HTTP status and contain this text. The agent signs the request with $agent_key.
ask() {
  local answer status proof
  proof=$("$work/agentsign" "$agent_key" "$work/mandate.json" POST "/companies/$1/actions/$2" < <(printf %s "${5:-}"))
  answer=$(curl -s -w '\n%{http_code}' -X POST "$broker/companies/$1/actions/$2" \
    -H "Authorization: Bearer $mandate" -H "Agent-Proof: $proof" --data-binary "${5:-}")
  status=${answer##*$'\n'}
  answer=$(printf '%s' "${answer%$'\n'*}") # without the line break at the end
  echo "   $1 $2 ${5:+$5 }-> $status $answer"
  [[ $status == "$3" && $answer == *"$4"* ]] || fail "expected $3 with \"$4\""
}

for tool in docker go curl jq; do
  command -v "$tool" >/dev/null || fail "$tool is not installed"
done
docker info >/dev/null 2>&1 || fail "Docker is not running"
for address in "$broker" "$authority"; do
  if curl -s -m 1 -o /dev/null "$address"; then fail "$address is in use, stop the other broker and authority first"; fi
done

step "Every container is locked down: read-only files, no special powers"
weak=$(compose --profile agents config --format json | jq -r '.services | to_entries[]
  | select(.value.read_only != true or .value.cap_drop != ["ALL"] or .value.security_opt != ["no-new-privileges:true"]) | .key')
[[ -z $weak ]] || fail "not locked down: $weak"

step "Create a signing key, a secret for dana and keys for two agents, and start the authority, the broker and four companies"
go build -o "$work" ./scripts/genkey ./scripts/addperson ./scripts/addagent ./scripts/addcompany ./scripts/give ./cmd/agentsign
(cd "$work" && ./genkey && ./addperson dana && ./addagent agent-1 && ./addagent thief && ./addcompany company-a && ./addcompany company-b) >/dev/null
secret=$(cat "$work/secrets/dana.secret")
agent_key="$work/secrets/agent-1.key"
start --build
echo "   ready"

# take ISSUED: the agent uses this mandate from now on.
take() {
  id=$(jq -er .id <<<"$1") || fail "no mandate: $1"
  mandate=$(jq -er .mandate <<<"$1")
  echo "$1" >"$work/mandate.json"
  echo "   mandate $id"
}

# give COMPANIES: dana gives the agent a new mandate. COMPANIES is JSON: the actions at each company, with the rules that
# the companies offer. The meaning of each action comes from the forms.
give() {
  local expires issued forms companies
  forms=$(curl -s "$authority/forms" -H "Authorization: Bearer $secret")
  companies=$(jq -c --argjson chosen "$1" '. as $forms | $chosen | with_entries(.key as $c |
    .value |= (map({key: ., value: ($forms[$c][.] | {rule, meaning})}) | from_entries))' <<<"$forms")
  expires=$(date -u -v+1H +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u -d '+1 hour' +%Y-%m-%dT%H:%M:%SZ)
  issued=$(curl -s "$authority/mandates" -H "Authorization: Bearer $secret" -d '{
    "agent": "agent-1",
    "agent_key": "'"$(cat "$work/secrets/agent-1.pub")"'",
    "companies": '"$companies"',
    "expires_at": "'"$expires"'"}')
  take "$issued"
}

# choose ANSWER...: dana answers the questions of the program scripts/give. It asks about cancel_policy, read_claim and
# update_address at company-a and then at company-b, then about cancel_line, change_plan, pay_bill, read_bill and
# send_bill at company-c and read_balance and transfer at company-d, then the number of hours, and a last yes.
choose() {
  (cd "$work" && printf '%s\n' "$@" | AUTHORITY_PEOPLE_URL="$authority" ./give dana agent-1) >"$work/screen" ||
    fail "the program did not sign: $(cat "$work/screen")"
  sed -n '/^===/,/^Everything/s/^/   /p' "$work/screen"
  take "$(cat "$work/secrets/mandate.json")"
}

step "Dana reads what the companies offer, and chooses for one hour: only read_claim, at both companies"
choose no alone no no alone no no no no no no no no 1 yes
grep -q "CANNOT be undone" "$work/screen" || fail "dana was not told what cannot be undone"

step "Only the authority can sign: the broker has the public key, and not the signing key"
files() { docker run --rm --network none --volumes-from "$(compose ps -q "$1"):ro" busybox ls /keys | tr '\n' ' '; }
echo "   authority: $(files authority)"
echo "   broker: $(files broker)"
[[ $(files authority) == *signing.key* ]] || fail "the check itself is broken: the authority has no signing key"
[[ $(files broker) == "companies.json signing.pub " ]] || fail "the broker has files that it must not have"

step "The mandate works at both companies"
ask company-a read_claim 200 '"claim":"in review"'
ask company-b read_claim 200 '"claim":"approved"'

step "An action that dana did not allow is denied"
ask company-a cancel_policy 403 "action not allowed"

step "A thief with a copy of the mandate and another key is denied"
agent_key="$work/secrets/thief.key"
ask company-a read_claim 403 "not signed by the agent's key"
agent_key="$work/secrets/agent-1.key"

# alerts COMPANY: what this company sees when it asks with its own secret.
alerts() { curl -s "$broker/alerts" -H "Authorization: Bearer $(cat "$work/secrets/$1.alerts.secret")"; }

step "Company-a sees the thief in its alerts. Company-b does not, and dana's name is not there"
seen=$(alerts company-a)
echo "   company-a: $seen"
[[ $(jq -r '.[].kind' <<<"$seen") == "mandate used without the agent's key" ]] || fail "expected one alert about the thief"
[[ $seen != *dana* ]] || fail "the alert names the person"
other=$(alerts company-b)
echo "   company-b: $other"
[[ $other == "[]" ]] || fail "company-b must not see what happened at company-a"

# reports: what dana sees about blocked requests.
reports() { curl -s "$authority/reports" -H "Authorization: Bearer $secret"; }

step "Dana hears about both: what her agent tried, and that someone else used her mandate"
seen=$(reports)
jq -c '.[]' <<<"$seen" | sed 's/^/   /'
[[ $(jq -c '.[] | select(.mandate == null) | [.agent, .blocked[0].action, .blocked[0].count]' <<<"$seen") == '["agent-1","cancel_policy",1]' ]] ||
  fail "expected one report about the agent"
[[ $(jq -r '.[] | select(.mandate != null) | .mandate' <<<"$seen") == "$id" ]] || fail "expected one report about the thief"

step "The agent cannot go around the broker"
from_agent() { docker run --rm --network agent-mandate-demo_agents busybox wget -qO- -T 3 "$@"; }
[[ $(from_agent http://broker:8080/hello 2>&1) == *hello ]] || fail "the agent cannot reach the broker"
echo "   agent -> broker: connected"
if from_agent --post-data= http://company-a:8080/customers/dana/actions/read_claim >/dev/null 2>&1; then
  fail "the agent reached company-a directly"
fi
echo "   agent -> company-a: no connection"
# By address too, because a name that is not found proves less than a closed network.
address=$(docker inspect -f '{{(index .NetworkSettings.Networks "agent-mandate-demo_authority").IPAddress}}' "$(compose ps -q authority)")
[[ $address ]] || fail "the authority has no address"
# from NETWORK URL: tries to read this address from a container in this network.
from() { docker run --rm --network "agent-mandate-demo_$1" busybox wget -qO- -T 3 "$2"; }
[[ $(from authority "http://$address:8081/hello" 2>&1) == *hello ]] || fail "the check itself is broken: the authority does not answer"
for place in "http://authority:8081" "http://authority:8082" "http://$address:8081" "http://$address:8082"; do
  answer=$(from agents "$place/hello" 2>&1) && fail "the agent reached the authority at $place"
  [[ $answer != *"server returned error"* ]] || fail "the agent reached the authority at $place"
done
echo "   agent -> authority: no connection"

step "One company cannot reach the other"
from_company_a() { docker run --rm --network agent-mandate-demo_company-a busybox wget -qO- -T 3 "$@"; }
[[ $(from_company_a http://company-a:8080/customers/dana/facts 2>&1) == *"in review"* ]] || fail "the test cannot reach company-a"
if from_company_a --post-data= http://company-b:8080/customers/dana/actions/cancel_policy >/dev/null 2>&1; then
  fail "company-a reached company-b directly"
fi
echo "   company-a -> company-b: no connection"

# approve CREDENTIAL STATUS TEXT: someone with this credential approves the request in $request.
approve() {
  local answer
  answer=$(curl -s -w ' %{http_code}' -X POST "$authority/approvals/$request/approve" -H "Authorization: Bearer $1")
  echo "   approve -> ${answer//$'\n'/}"
  [[ $answer == *"$2" && $answer == *"$3"* ]] || fail "expected $2 with \"$3\""
}

step "Dana can be stricter than company-a: with this mandate she is asked also about reading"
choose no ask no no no no no no no no no no no 1 yes
ask company-a read_claim 202 "waiting for approval"
request=$(curl -s "$authority/approvals" -H "Authorization: Bearer $secret" | jq -er '.[0].id') || fail "dana was not asked"
answer=$(curl -s -X POST "$authority/approvals/$request/refuse" -H "Authorization: Bearer $secret")
echo "   dana -> $answer"
[[ $answer == *refused* ]] || fail "dana could not refuse"

step "But not less strict: a mandate that lets the agent cancel alone is refused"
answer=$(curl -s "$authority/forms" -H "Authorization: Bearer $secret" | jq --arg key "$(cat "$work/secrets/agent-1.pub")" \
  '{agent: "agent-1", agent_key: $key, expires_at: (now + 3600 | todate),
    companies: {"company-a": {cancel_policy: {rule: "allow", meaning: .["company-a"].cancel_policy.meaning}}}}' |
  curl -s "$authority/mandates" -H "Authorization: Bearer $secret" -d @-)
echo "   $answer"
[[ $answer == *"asks the person every time"* ]] || fail "expected a refusal"

step "Dana gives a wider mandate: cancelling too, but only at company-a. It still waits for her approval"
give '{"company-a": ["read_claim", "cancel_policy"], "company-b": ["read_claim"]}'
ask company-b cancel_policy 403 "action not allowed"
ask company-a cancel_policy 202 "waiting for approval"
request=$(curl -s "$authority/approvals" -H "Authorization: Bearer $secret" | jq -er '.[0].id') || fail "dana was not asked"
claim=$(curl -s "$authority/approvals" -H "Authorization: Bearer $secret" | jq -r '.[0].claim')
echo "   dana also sees her claim at company-a: $claim"
[[ $claim == "in review" ]] || fail "dana was not told about the open claim"

step "The agent cannot approve its own request. Dana can, once"
approve "$mandate" 401 "personal secret"
approve "$secret" 200 '"policy":"cancelled"'
approve "$secret" 404 "no such request"

step "Dana revokes the mandate once"
revoked=$(curl -s -X POST "$authority/mandates/$id/revoke" -H "Authorization: Bearer $secret")
echo "   $revoked"
[[ $revoked == *"revoke recorded"* ]] || fail "the revoke was not recorded"

step "It stops working at both companies"
ask company-a read_claim 403 "mandate revoked"
ask company-b read_claim 403 "mandate revoked"

step "Delete all the containers and start again: the mandate is still revoked"
compose down
start
ask company-a read_claim 403 "mandate revoked"
ask company-b read_claim 403 "mandate revoked"

step "A phone company, with its own actions. Dana lets the agent pay up to 100 alone and 150 in total, and with her yes up to 300 and 400 in total"
choose no no no no no no no ask alone 100 150 300 400 alone no no no 1 yes
ask company-c read_bill 200 '"bill":"420.00"'
ask company-c pay_bill 200 '"bill":"340.00"' '{"amount":"80.00"}'
ask company-c pay_bill 403 "over the limit of the mandate" '{"amount":"300.01"}'
ask company-c pay_bill 403 "missing or not valid" '{"amount":"-80.00"}'
ask company-c change_plan 400 "outside the limits" '{"from":"2020-01-01","plan":"plus"}'
ask company-c cancel_line 403 "action not allowed"

step "Many small payments: a second 80 is under the limit for one payment, and over the total, so dana is asked. She says no"
ask company-c pay_bill 202 "waiting for approval" '{"amount":"80.00"}'
request=$(curl -s "$authority/approvals" -H "Authorization: Bearer $secret" | jq -er '.[0].id') || fail "dana was not asked"
answer=$(curl -s -X POST "$authority/approvals/$request/refuse" -H "Authorization: Bearer $secret")
echo "   dana -> $answer"
[[ $answer == *refused* ]] || fail "dana could not refuse"

step "Dana approves a larger payment. After it, even she cannot go over the total that she signed"
ask company-c pay_bill 202 "waiting for approval" '{"amount":"250.00"}'
waiting=$(curl -s "$authority/approvals" -H "Authorization: Bearer $secret" | jq -c '.[0]')
echo "   dana sees: $(jq -r '.amount + ", " + .says + ", " + .changes' <<<"$waiting")"
[[ $(jq -r .amount <<<"$waiting") == "250.00 ILS" ]] || fail "dana did not see the amount"
echo "   paid before: $(jq -r '.paid + " of " + .total' <<<"$waiting")"
[[ $(jq -r '.paid + " of " + .total' <<<"$waiting") == "80.00 of 400.00 ILS" ]] || fail "dana did not see what was paid"
request=$(jq -r .id <<<"$waiting")
approve "$secret" 200 '"bill":"90.00"'
ask company-c pay_bill 403 "together are over the limit" '{"amount":"70.01"}'
ask company-c pay_bill 200 '"bill":"20.00"' '{"amount":"70.00"}'

step "A bank. Dana writes to whom the agent may pay, and which address gets a copy of her phone bill"
choose no no no no no no no no no no alone "accountant office@accountant.example" "" \
  alone alone "landlord 1111" "" 4000 8000 5000 9000 1 yes
grep -q "Your list: landlord (1111)" "$work/screen" || fail "dana did not see her list before signing"
ask company-d transfer 200 '"balance":"5000.00"' '{"amount":"4000.00","to":"1111"}'
ask company-c send_bill 200 '"bill_sent_to":"office@accountant.example"' '{"to":"office@accountant.example"}'

step "A stranger told the agent that both changed, and the agent believes it. Dana is warned, and nothing is sent"
ask company-d transfer 202 "waiting for approval" '{"amount":"1.00","to":"9999"}'
ask company-c send_bill 202 "waiting for approval" '{"to":"office@accountant-new.example"}'
waiting=$(curl -s "$authority/approvals" -H "Authorization: Bearer $secret")
jq -r '.[] | "   dana sees: \(.action) to \(.target), and she knows only \([.targets[] | .name + " " + .value] | join(", "))"' <<<"$waiting"
[[ $(jq -c '[.[] | [.target, .target_name, .targets[0].name]]' <<<"$waiting") == \
  '[["9999","","landlord"],["office@accountant-new.example","","accountant"]]' ]] || fail "dana was not warned"
for request in $(jq -r '.[].id' <<<"$waiting"); do
  [[ $(curl -s -X POST "$authority/approvals/$request/refuse" -H "Authorization: Bearer $secret") == *refused* ]] || fail "dana could not refuse"
done
ask company-d transfer 403 "refused this request" '{"amount":"1.00","to":"9999"}'
ask company-d transfer 400 "not the fields" '{"amount":"1.00","to":"1111","name":"landlord"}'

step "The agent tries again what it may not do. Dana did not ask for it, so she stops all its mandates"
give '{"company-a": ["read_claim"], "company-b": ["read_claim"]}'
ask company-a cancel_policy 403 "action not allowed"
ask company-b read_claim 200 '"claim":"approved"'
answer=$(curl -s -X POST "$authority/reports/revoke" -H "Authorization: Bearer $secret" -d '{"agent": "agent-1"}')
echo "   $answer"
[[ $(jq -r .revoked <<<"$answer") -ge 1 && $answer == *read_claim* ]] || fail "expected a revoke, and what was allowed"
ask company-a read_claim 403 "mandate revoked"
ask company-b read_claim 403 "mandate revoked"
[[ $(reports) == "[]" ]] || fail "dana must not be called again about a mandate that she revoked"

step "While the authority is down, the broker cannot check a revoke, so it denies"
give '{"company-a": ["read_claim"]}'
ask company-a read_claim 200 '"claim":"in review"'
compose stop authority
ask company-a read_claim 403 "cannot check revocation"

printf '\nDEMO PASSED\n'
