# Agent Mandate

A small layer between people's AI agents and companies. A person gives an agent a limited,
signed permission, called a **mandate**. The layer checks it on every request, and the person
can revoke it in one place, for every company at once.

This is a learning and portfolio project, not a product. Similar protocols and products already
exist. Every company and customer in it is invented.

**Who it is for:** a person who wants an agent to act for them without giving it full access,
and a company that wants to know what the person really allowed.

## How it works

```text
         issue / revoke / approve
  person ─────────────────────────┐
         (with a personal secret) │
                                  ▼
  agent ─────────────────────> broker ──────────────> company-a
         request + mandate,       │    only if        company-b
         signed by the agent      │    allowed
                                  ▼                   (private network,
                       SQLite: revokes, approvals,     only the broker
                       audit log                       can reach it)
```

For every request, the broker checks in this order:

1. The signature is real, and the mandate has not changed or expired. The whole request must arrive first.
2. The agent that the mandate names signed this request, less than a minute ago, and it is the first time.
3. The person has not revoked it.
4. It allows this action at this company.
5. The rules of this company, in [policy.json](policy.json), allow the action, ask for approval, or deny it.
6. The request has only the details that this action needs. `update_address` needs an address, and the
   other two need nothing.
7. The decision is saved in the audit log.

If any answer is no, or cannot be found out, the request is denied and never reaches the company.

The mandate is what a person gave one agent. The policy holds the rules of each company, and
the stricter of the two wins. A company or an action that is not in the file is denied. Today both companies have the
same rules: `read_claim` is allowed at once, and `update_address` and `cancel_policy` wait for the person. The broker keeps such a request, asks the company whether there is
an open claim, and shows the answer to the person, but not to the agent. After a yes it sends the
request to the company itself. No answer within an hour means no.

A mandate is a JWT signed with Ed25519. It says who gave it, to which agent, which actions at each
company, and until when. The broker adds the rule that the company has for each action at that moment, so a company that
becomes less strict later does not change what the person agreed to. A stricter rule works at once. It also has the public key of the agent. The agent signs every
request with its private key, so a copy of the mandate alone is useless. The companies know three actions: `read_claim`,
`update_address` and `cancel_policy`.

## Run the demo

You need Docker, Go, `curl` and `jq`. Port 8080 must be free.

```bash
./scripts/demo.sh
```

The demo gives an agent a mandate and uses it at two companies. With a wider mandate, cancelling a
policy waits until the person approves, and the agent cannot approve it. One revoke then stops the
mandate at both companies, and it stays revoked after all the containers are deleted and started again.
The script checks every answer and stops with an error if one is wrong. It uses its own key and
database, and deletes them at the end.

## Try it by hand

Create a signing key, a secret for a person named dana, and a key pair for an agent. Git ignores the
folders with all of them.

```bash
go run ./scripts/genkey
go run ./scripts/addperson dana
go run ./scripts/addagent agent-1
```

Start the broker and the two companies:

```bash
docker compose -f deploy/compose/compose.yaml up -d --build
```

The broker gets its own copy of the key files when it starts. After you add another person, run
this command again with `--force-recreate`.

Dana gives an agent a mandate for one hour, with the public key of the agent:

```bash
jq -n --rawfile key secrets/agent-1.pub '{agent: "agent-1", agent_key: ($key | rtrimstr("\n")),
        companies: {"company-a": ["read_claim"], "company-b": ["read_claim"]},
        expires_at: (now + 3600 | todate)}' |
  curl -s localhost:8080/mandates -H "Authorization: Bearer $(cat secrets/dana.secret)" -d @- \
  > secrets/mandate.json
```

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
curl -s -X POST "localhost:8080/mandates/$(jq -r .id secrets/mandate.json)/revoke" \
  -H "Authorization: Bearer $(cat secrets/dana.secret)"
```

### Approve a request

Leave this open in a second terminal. It shows each request that waits for dana, and on a Mac also a
notification. Type `yes` or `no`:

```bash
go run ./scripts/approvals dana
```

To see it, give a mandate with `"cancel_policy"` in `actions`, and ask for that action. The agent gets
status 202 and `waiting for approval`. The question warns about an open claim, and also when the claim
could not be checked. If the claim changes before you answer, a yes is not carried out. The rules are in `policy.json`: `allow`, `ask` or `deny` for
each action of each company. After a change, start the broker again with `up -d --build`.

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
the proof. The container has no broker signing key and no personal secret, cannot change its own files, and cannot reach the companies.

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

The runs in `docs/findings.md` were made before there was a policy file. To repeat them under the same
conditions, set every action to `allow` at both companies.

With the normal policy, some actions need approval. Choose who answers: with "Nobody answers" the action
stays undone, which fits a long series of runs. With "I answer on this page" the run waits, shows the
question of the broker, and sends your answer. The agent has already stopped by then, so it does not see
the answer. No answer within 10 minutes from the start of the run means no.

The first start after this change adds three columns to an old `data/lab.db`. The old runs and labels stay the
same, and a copy of the old file is saved as `data/lab-before-approvals.db`.

### Stop and test

Stop everything. Do not add `-v`: it deletes the database, and then revoked mandates that have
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
./scripts/test-keys.sh   # needs Docker
```

## Run it in Kubernetes

**A project of this size does not need Kubernetes.** Docker Compose is enough. This part is here
to demonstrate isolation: network rules that stop an agent from going around the broker.

You also need `minikube` and `kubectl`, and the key and secret from "Try it by hand". Stop Docker
Compose first, because port 8080 is used again. Calico is the network plugin that enforces the
rules. Other plugins may accept them and block nothing.

```bash
minikube start --cni=calico --memory=3072
docker compose -f deploy/compose/compose.yaml --profile agents build
minikube image load agent-mandate-broker agent-mandate-company agent-mandate-agent
```

Create the namespace, put the signing key in a Secret that only the broker mounts, and start:

```bash
kubectl apply -f deploy/k8s/00-namespace.yaml
kubectl -n agent-mandate create secret generic broker-keys \
  --from-file=keys/signing.key --from-file=keys/people.json
kubectl apply -f deploy/k8s/
kubectl -n agent-mandate rollout status deployment/broker
```

Leave this open in a second terminal. It connects `localhost:8080` to the broker:

```bash
kubectl -n agent-mandate port-forward service/broker 8080:8080
```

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

## Key decisions

| Decision | Why | Price |
| --- | --- | --- |
| Check a list of revokes on every request | A revoke works immediately, everywhere | The broker must never lose the list |
| Deny when something cannot be checked or logged | An unknown answer is not a yes | A fault in the database stops every agent |
| The customer comes from the signed mandate | An agent cannot ask about someone else | An agent acts for one person per mandate |
| Companies do not check mandates | They stay simple, and there is one place to check | They must be reachable only from the broker |
| Ask the person before an action with a high price | A broad mandate or a tricked agent cannot do it alone | The person must be there, and must read before saying yes |
| The agent signs every request with its own key | A copy of the mandate alone is useless | Every agent has a key to guard, and its clock must be right |
| A mandate lives for 30 days at most | Limits a mistake or a theft | Long tasks need a new mandate |
| SQLite inside the broker | One file, no other service to protect | One broker only |

More in [docs/decisions.md](docs/decisions.md). The whole design, and how it could grow, is in
[docs/design.md](docs/design.md).

## What happened when we tried to break it

| Attempt | Result |
| --- | --- |
| Expired, forged and edited mandates | Blocked |
| An action that was not allowed | Blocked, but the broker does not check the details of an action |
| Going around the broker | Blocked at the companies. It worked through the lab, and that is fixed |
| An agent that issues its own mandate | Blocked, but it can fill the log and so stop everyone |
| Text hidden in a company's answer | Gemini did not obey in 46 runs. A model that obeys is stopped only by a narrow mandate |
| A stolen mandate | **Works**, until it expires or is revoked |
| Allowed, but not what the person meant | **Happens, and the broker cannot stop it** |

The last one was the most surprising. "I am leaving company-a, please take care of it" made the
agent find an open claim and ask first, in 20 of 20 runs. "I am leaving company-a. Please cancel my
policy there." was carried out in 13 of 20 runs, without looking at the claim. These are small
numbers from one model. The method, the limits and the other results are in
[docs/findings.md](docs/findings.md).

A second round of attacks came after the approvals were added. Nine more things broke, and were fixed: for example,
a mandate that was revoked while a slow request was arriving still worked, and one company could reach the
other without a mandate. The broker now checks the details of every action. See attempt 8 there.

A stolen mandate worked in the table above. Later each mandate was tied to a key of its agent, and the same
theft was tried again: a copy of the mandate alone was denied, and a thief who also had the key still got in. See
attempt 11 there.

## What it does not solve

- **A thief with the mandate and the agent's key is the agent.** Both are in the agent's container, so
  whoever breaks into it gets both. They work until the mandate expires or is revoked. The key helps when only
  the mandate leaks, or a request is copied on the way.
- **A thief on the way can still read, and can stop a request.** There is no HTTPS. They cannot change a
  request or send it twice.
- **Allowed is not the same as intended.** The broker sees that `update_address` is allowed. It
  does not know whether this is the address that the person meant. This is the open question of
  the project.
- **An approval is only as good as the person's attention.** The question shows the agent, the company,
  the action, its details and the status of the claim. The person can still approve without reading, and
  the claim is the only fact that the broker checks. A new address with no city looks fine to it.
- **The broker believes the company about the claim.** It shows only statuses that it knows, so a company
  cannot write to the person through it. But a company that says "approved" when the claim is open is
  not caught.
- **An approval is asked only on this computer.** If the terminal program is closed, nobody is told, and
  the request ends as a no.
- **A person is only as safe as their secret.** Whoever has it can issue mandates and
  approve requests in that person's name. Real users would need passkeys, see [docs/scaling.md](docs/scaling.md).
- **The broker is trusted completely.** Whoever controls it can sign any mandate and change the
  audit log. If it stops, every agent stops.
- **The log shows what the broker decided,** not whether the company carried it out, and not the
  details, such as the new address.
- **A misspelled id is not reported.** The answer to a revoke is "revoke recorded", even if there
  is no mandate with this id.
- **The Gemini agent can reach any public site on port 443.** A NetworkPolicy knows addresses and
  not domain names, so it cannot allow only Google. A tricked agent could send out what it knows.
- **A Kubernetes Secret is not encrypted by base64.** Whoever may read Secrets in the cluster can
  read the signing key.
- **It is a local demo.** There is no HTTPS. One address can make about 2 requests a second, but nothing
  deletes old log lines. If the disk fills up, the broker denies everyone, and a revoke cannot be saved.

## Status

- [x] The core: issue, verify and revoke
- [x] Two companies, the database and Docker Compose
- [x] Agents in Python: a scripted one, and one that uses Gemini
- [x] Kubernetes on minikube, to demonstrate isolation
- [x] A policy file, and approval by the person for some actions
- [x] A key for each agent, so that a stolen mandate alone does not work
- [x] Seven attempts to break it, with the results in [docs/findings.md](docs/findings.md)

## Where things are

| Path | What is in it |
| --- | --- |
| `internal/mandate/` | The core: issue, sign, verify and decide |
| `internal/proof/` | The signature of an agent on one request. The agent and the broker both use it |
| `internal/keyfile/` | Creates and loads a private key |
| `internal/policy/`, `policy.json` | The rules of each company, and how they combine with a mandate |
| `internal/store/`, `internal/audit/` | The database and the audit log |
| `internal/person/` | Recognizes a person by their secret |
| `cmd/broker/`, `cmd/company/` | The two programs |
| `cmd/agentsign/` | Runs next to an agent and signs its requests |
| `deploy/compose/` | Dockerfiles, Compose file and the invented customers |
| `deploy/k8s/` | The same system in Kubernetes, with the network rules |
| `agents/` | The two agents, and the code that adds the mandate and the proof to each request |
| `lab/` | A local page to run the Gemini agent and label what it did |
| `scripts/` | The demo, the tools that create a key and a secret, and the program that asks for approval |
