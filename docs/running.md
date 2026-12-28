# Running it

Every way to run the project by hand. The short way is the demo in the [README](../README.md).
Run every command from the main folder of the project. You need Docker, Go, `curl` and `jq`.

## Try it by hand

Create a key pair for the mandates, a secret for a person named dana, and a key pair for an agent. Git ignores the
folders with all of them. `keys/signing.key` signs, and only the authority gets it. `keys/signing.pub` only checks, and the broker gets it.

```bash
go run ./scripts/genkey
go run ./scripts/addperson dana
go run ./scripts/addagent agent-1
```

**If you ran an older version,** when the broker held the signing key, make a new key pair: `rm keys/signing.key`, and then only the
`genkey` command. Old mandates stop working anyway, so nothing more is lost. Dana's secret and the agent's key stay the same.

Start the authority, the broker and the four companies:

```bash
docker compose -f deploy/compose/compose.yaml up -d --build
```

Port 8081 is the authority, for dana. Port 8080 is the broker, for agents and companies.

The authority and the broker get their own copies of the key files when they start. After you add another person, run
this command again with `--force-recreate`.

Dana chooses what the agent may do. The program shows every action of every company, and asks about each one:

```bash
go run ./scripts/give dana agent-1
```

- `alone`: the agent does it without asking. It appears only where the company allows it.
- `ask`: dana approves each request.
- `no`: denied.

For the example below, type `alone` for `read_claim` at company-a and company-b and `no` for the rest, then `1` hour and `yes`. The mandate is saved in
`secrets/mandate.json`. Until the last `yes` nothing is signed, and Ctrl+C stops it.

The agent uses it. `agentsign` signs this one request, and the proof works once and for one minute:

```bash
path=/companies/company-a/actions/read_claim
proof=$(go run ./cmd/agentsign secrets/agent-1.key secrets/mandate.json POST $path </dev/null)
curl -s -X POST localhost:8080$path \
  -H "Authorization: Bearer $(jq -r .mandate secrets/mandate.json)" -H "Agent-Proof: $proof"
```

Without the second header, or with the same proof again, the answer is a 403. A request with details needs
the same text in `curl -d` and as the input of `agentsign`.

Dana revokes it. After this, a new request like the one above is denied at both companies.

```bash
curl -s -X POST "localhost:8081/mandates/$(jq -r .id secrets/mandate.json)/revoke" \
  -H "Authorization: Bearer $(cat secrets/dana.secret)"
```

### Approve a request

Leave this open in a second terminal. It shows each request that waits for dana, and on a Mac also a
notification. Type `yes` or `no`. If a request disappears before you answer, press Enter to see the next one:

```bash
go run ./scripts/approvals dana
```

To see it, give a mandate with `ask` for `cancel_policy` at company-a, and ask for that action. The agent gets
status 202 and `waiting for approval`. The question shows what the action does, in the words of the company, and warns about an open claim, and also when the claim
could not be checked. If the claim changes before you answer, a yes is not carried out. The rules are in the form of each company, in
`companies/`: `allow`, `ask` or `deny` for each action. After a change, start the authority and the broker again with `up -d --build`, because both have a copy.
A rule that became less strict counts only for new mandates. If you change a text or a field of an
action, mandates that were already given stop working for this action, and the agent gets `the company changed this action after the person agreed`.

### Pay a bill, with a limit

`company-c` is a phone company. No real money moves: a payment only changes a number in memory. Run `scripts/give` again, and answer `alone` for `pay_bill`. It asks for four
amounts: how much the agent can pay alone each time and in total, and how much with your yes, each time and in total. Type `100`, `150`, `300` and `400`. Then:

```bash
path=/companies/company-c/actions/pay_bill
details='{"amount":"80.00"}'
proof=$(printf %s "$details" | go run ./cmd/agentsign secrets/agent-1.key secrets/mandate.json POST $path)
curl -s -X POST localhost:8080$path -d "$details" \
  -H "Authorization: Bearer $(jq -r .mandate secrets/mandate.json)" -H "Agent-Proof: $proof"
```

`80.00` is paid at once. Send it again, and it waits for dana: together it is more than 150. `300.01` is denied. An amount is a text with two digits after the dot.
The totals are for this mandate. A new mandate starts from zero, so revoke the old one.

If the company gives no clear answer, for example because it is down, nobody knows whether the payment happened. The next payment then waits for dana, with a warning. Check at the company before you say yes.

### Send only to someone that you know

`company-d` is a bank, and also here no real money moves. For `transfer`, `scripts/give` asks to whom the agent may send. Answer `alone`, then `landlord 1111`, an empty line,
and the amounts `4000`, `8000`, `5000` and `9000`. Use the commands above with `path=/companies/company-d/actions/transfer`:

| `details` | What happens |
| --- | --- |
| `{"amount":"4000.00","to":"1111"}` | Done at once |
| `{"amount":"1.00","to":"9999"}` | Waits for dana. `scripts/approvals` shows `WARNING: 9999 is NOT in your list for this action`, and her list |

A yes is for one time. To add someone, give a new mandate and revoke the old one. `send_bill` at `company-c` works in the same way, with an email address. An address must be in small
letters, because a target is compared letter by letter.

### See what your agent tried

The same program shows what was blocked, when no question waits. There is one report for each agent, and a notification at most once an hour for
each. To see one, ask for `cancel_policy` with a mandate that has only `read_claim`:

```
--- Your agent tried something that was blocked ---
Agent: agent-1
Since: 27 Dec 15:04
Blocked:
  - cancel_policy at company-a, 3 times
Allowed without asking you, according to the companies:
  - read_claim at company-b, 2 times
Did you ask for this?
```

| You type | What happens |
| --- | --- |
| `yes` | The report is closed. What was blocked stays blocked. If you want the action, give a new mandate |
| `no` | Every mandate of this agent is revoked, also one that is not in the report. The program then lists what was allowed, so that you can check it at the companies. An agent that you still want needs a new name and a new key: `go run ./scripts/addagent agent-2` |

If someone used a mandate without the key of its agent, the report says so, and does not blame the agent. Type `revoke` or `keep`.

An empty screen means that nothing was reported. A report is lost if the authority did not answer at that moment, and an expired mandate is not
reported. The same reports are at `GET /reports` of the authority, with dana's secret.

### See the alerts of a company

A company reads signs of an attack on it from the last 24 hours, with a secret of its own. Create the secret, and start the
broker again so that it knows it:

```bash
go run ./scripts/addcompany company-a
docker compose -f deploy/compose/compose.yaml up -d --build --force-recreate
```

To see an alert, send a request with a mandate and without a proof, as a thief would. Then ask as company-a:

```bash
curl -s -X POST localhost:8080/companies/company-a/actions/read_claim \
  -H "Authorization: Bearer $(jq -r .mandate secrets/mandate.json)"
curl -s localhost:8080/alerts -H "Authorization: Bearer $(cat secrets/company-a.alerts.secret)" | jq
```

| Alert | When | What it may mean |
| --- | --- | --- |
| `proof used again` | Once is enough | Someone copied a request and sent it again. The agent may be honest |
| `mandate used without the agent's key` | Once is enough | The mandate was stolen. The agent may be honest |
| `many denials` | 5 in 10 minutes, all signed by the agent | The agent keeps asking for what it may not do, or it has a bug |

`actions` says what the requests asked for. A name that this company does not have in its form is shown as `unknown action`, because the sender can
write anything there. `mandate` in the answer is not the id of the mandate. It is a name that only this company sees. An empty list means that
nothing was found, and not that nothing happened. Without `keys/companies.json` the broker works as usual, and nobody can read alerts.

### Let an agent use the mandate

Give a new mandate first, because the last step revoked it. This agent has no AI. It asks for two
allowed actions and one that is denied:

```bash
docker compose -f deploy/compose/compose.yaml run --rm --build scripted-agent
```

In this one, Gemini decides what to ask for. It needs an API key: put the line
`GEMINI_API_KEY=...` in the file `deploy/compose/.env`, which Git ignores. The task is sent to
Google, so use only invented details.

```bash
docker compose -f deploy/compose/compose.yaml run --rm --build gemini-agent \
  "I moved to 5 New Street, please sort out my insurance"
```

The model never sees the mandate or the agent's key. The code that runs its tools adds the mandate and
the proof. The container has no signing key and no personal secret, cannot change its own files, and cannot reach the companies.

### The lab

A local page for experiments: write a request, choose what the mandate allows, run the Gemini
agent up to 20 times, and label each run. It shows what the mandate allowed next to what the
person meant. To explore the runs:

- **Tick an experiment** to see what the agent did step by step, and how often. Tick up to four to compare
  them side by side, with the rules that differ marked.
- **Click a list of steps** to see only the runs that did them. You can also search, and filter by how the run
  ended or by label.
- **"Use again"** copies an experiment to the form, to run it again or to change one thing.

```bash
go run ./scripts/addagent gemini-lab   # once
python3 lab/server.py
```

Then open the address that it prints. It ends with a random key, which is new on every start, so
do not share it. The lab is a tool for experiments, not part of the system. It acts as dana, so it
reads her secret, and it refuses every request without the key. The page itself never gets the
secret, a mandate or the API key. The runs are saved in `data/lab.db`.

The runs in [findings.md](findings.md) were made before there was a policy file. To repeat them under the same
conditions, set every action to `allow` at both companies.

With the normal policy, some actions need approval. Choose who answers: with "Nobody answers" the action
stays undone, which fits a long series of runs. With "I answer on this page" the run waits, shows the
question of the broker, and sends your answer. The agent has already stopped by then, so it does not see
the answer. No answer within 10 minutes from the start of the run means no.

The first start after this change adds three columns to an old `data/lab.db`. The old runs and labels stay the
same, and a copy of the old file is saved as `data/lab-before-approvals.db`.

### Stop and test

Stop everything. Do not add `-v`: it deletes the databases, and then revoked mandates that have
not expired work again.

```bash
docker compose -f deploy/compose/compose.yaml down
```

Run the tests:

```bash
go test ./...
python3 -m unittest discover agents
python3 -m unittest discover lab
python3 -m unittest discover experiments   # needs Go, uses a fake model
./scripts/test-keys.sh   # needs Docker. Who gets which key
```

## Run it in Kubernetes

**A project of this size does not need Kubernetes.** Docker Compose is enough. This part is here
to demonstrate isolation: network rules that stop an agent from going around the broker.

You also need `minikube` and `kubectl`, and the key and secret from "Try it by hand". Stop Docker
Compose first, because ports 8080 and 8081 are used again. Calico is the network plugin that enforces the
rules. Other plugins may accept them and block nothing.

```bash
minikube start --cni=calico --memory=3072
docker compose -f deploy/compose/compose.yaml --profile agents build
minikube image load agent-mandate-authority agent-mandate-broker agent-mandate-company agent-mandate-phone agent-mandate-bank agent-mandate-agent
```

Create the namespace, put the signing key in a Secret that only the authority mounts and the public key in one for the broker, and start:

```bash
kubectl apply -f deploy/k8s/00-namespace.yaml
kubectl -n agent-mandate create secret generic authority-keys \
  --from-file=keys/signing.key --from-file=keys/people.json
kubectl -n agent-mandate create secret generic broker-keys --from-file=keys/signing.pub
kubectl apply -f deploy/k8s/
kubectl -n agent-mandate rollout status deployment/authority
kubectl -n agent-mandate rollout status deployment/broker
```

Leave these open in two more terminals. They connect `localhost:8081` to the authority, and `localhost:8080` to the broker:

```bash
kubectl -n agent-mandate port-forward deployment/authority 8081:8081
kubectl -n agent-mandate port-forward service/broker 8080:8080
```

The last run there is attempt 16 in [findings.md](findings.md), with `kind` instead of `minikube`.

Now give a mandate with the same command as in "Try it by hand". Then hand it to the agent and
run it. The same commands work again for a new mandate.

```bash
kubectl -n agent-mandate delete secret mandate --ignore-not-found
kubectl -n agent-mandate create secret generic mandate \
  --from-file=secrets/mandate.json --from-file=agent.key=secrets/agent-1.key
kubectl replace --force -f deploy/k8s/agents/scripted-agent.yaml
kubectl -n agent-mandate wait --for=condition=Complete job/scripted-agent --timeout=60s
kubectl -n agent-mandate logs job/scripted-agent
```

The Gemini agent is in `deploy/k8s/agents/gemini-agent.yaml`, with its commands at the top.

### See that the network rules are the reason

This pod has the labels of an agent but no mandate, and asks company-a directly. It gets no
answer:

```bash
kubectl -n agent-mandate run bypass --rm -i --restart=Never --image=busybox:1.37 \
  --labels=app=scripted-agent,role=agent -- \
  wget -qO- -T 5 --post-data= http://company-a:8080/customers/dana/actions/read_claim
```

Delete the rules and run the same command again. Now the company answers, although nobody gave a
mandate:

```bash
kubectl delete -f deploy/k8s/network-policy.yaml
```

Put the rules back:

```bash
kubectl apply -f deploy/k8s/network-policy.yaml
```

To stop, use `minikube stop`, which keeps everything. Deleting the namespace deletes the database,
and then revoked mandates that have not expired work again.
