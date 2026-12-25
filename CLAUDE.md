# Agent Mandate (working name)

A small, neutral layer that sits between people's AI agents and companies.
A person gives an agent a limited, signed permission (a "mandate"). The layer checks it
on every request, and the person can revoke it in one place, for every company at once.

**The one-sentence demo:** two different agents, two different fake companies, one layer
in the middle. Revoke a mandate once, and it stops working at both companies.

This is a learning and portfolio project, not a product. Similar protocols and products
already exist, so never describe it as new or first in the README.

## About me and how to work with me

- Third-year software engineering student. I know Python and Java.
- I have done basic Docker (build, run, logs) and basic Kubernetes (minikube, pods,
  secrets, debugging broken pods).
- Assume I am new to Go, JWT and OAuth. Explain them the first time they come up.
- **Talk to me in simple Hebrew.** Code, comments, commit messages and README in English.

### Rules for you, Claude Code

1. **You write the code, and I work through it with you.** For each step: say in a few
   sentences what we are about to build and why, write a small piece (one function or one
   file, not a whole stage), run it, then walk me through the important lines.
2. Go deeper on `internal/mandate/` (issuing, verifying, revoking). It is the heart of the
   project, and I must be able to explain it without help. Keep boilerplate explanations
   short. After each step, stop so I can ask questions before you continue.
3. Work on **one stage at a time**, in small steps. Do not start the next stage until the
   "Done when" list passes and I say to continue.
4. Do not add features, dependencies or abstractions that are not in this file.
   If you think one is needed, ask first and explain the tradeoff.
5. When there is a real design decision, show me the options and the tradeoff, and let me
   choose. Record the choice in `docs/decisions.md` in two or three lines.
6. At the end of every stage, ask me three interview-style questions about what we built,
   and correct my answers honestly.
7. Tell me when I am wrong. Never say that something works unless you ran it.

## Architecture

```
person --(issue / revoke)--> broker
agent  --(request + mandate)--> broker --(only if allowed)--> company A or B
```

- **broker** (Go): issues, verifies and revokes mandates, forwards allowed requests,
  and writes an audit log.
- **company** (Go): one program run twice with different configuration, as two fake
  insurance companies. It has fake customers and simple service actions.
- **agents** (Python): a scripted agent, and later a real one using Gemini.

### A mandate contains

| Field | Meaning |
| --- | --- |
| `id` | Unique id, used for revocation |
| `person` | Who gave the permission |
| `agent` | Which agent received it |
| `companies` | Where it is valid |
| `actions` | What is allowed. Anything not listed is denied |
| `expires_at` | When it stops being valid |

It is a JWT signed with Ed25519 (`EdDSA`). Map the fields to standard JWT claims where one
fits (`jti`, `sub`, `aud`, `exp`, `iss`), and explain that mapping to me.

### Company actions

- `read_claim`: read the status of a claim
- `update_address`: change the customer's address
- `cancel_policy`: cancel a policy

### Security rules that must always hold

- **Deny by default.** A missing, unreadable or unknown value means "no".
- If the broker cannot check revocation, it denies the request.
- The verifier accepts only `EdDSA`. It never trusts the algorithm named in the token.
- The customer is taken from the verified mandate, never from what the agent wrote.
- Issuing and revoking need the person's credential, which the agent must never have.
- The agent never has the signing key.
- Every decision is logged with time, mandate id, action, company, result and reason.
  Never log the token itself.

## Stages

### Stage 1: the core, in Go only

No AI, Docker or database. Keep revocations in memory. Use the standard library plus one
JWT library (`github.com/golang-jwt/jwt/v5`).

- `POST /mandates`: issue (person's credential required)
- `POST /verify`: given a mandate, a company and an action, answer allow or deny + reason
- `POST /mandates/{id}/revoke`: revoke (person's credential required)

Start with a hello-world HTTP server so I can learn Go basics: packages, structs, errors,
interfaces and tests.

**Done when**
- [ ] Table-driven tests cover: valid, expired, revoked, changed payload, wrong signing
      key, wrong algorithm, wrong company, action not allowed
- [ ] `go test ./...` and `go vet ./...` pass
- [ ] I can explain how a signature proves that nobody changed the mandate

### Stage 2: two companies, with Docker Compose

- Add the company service and run it twice.
- Add `POST /companies/{company}/actions/{action}` to the broker: verify, then forward.
- Store revocations and the audit log in SQLite on a volume. Before we do it, ask me what
  would happen to revoked mandates if the broker restarted with memory only.
- Use multi-stage Dockerfiles and small images.
- Put the companies on a network that only the broker can reach.

**Done when**
- [ ] `docker compose up` starts everything
- [ ] One mandate works at both companies; after one revoke it fails at both
- [ ] A revoked mandate is still revoked after a broker restart
- [ ] A script, `scripts/demo.sh`, shows this from start to finish

**This is already a complete project. Write the first README here.**

### Stage 3: the agents, in Python

- First a scripted agent with no AI, so that problems are easy to locate.
- Then a Gemini agent with one tool per company action. The API key comes from an
  environment variable.
- The mandate is attached by the code that runs the tool. It is never placed in the
  model's prompt or context.
- Harden the agent container: non-root user, read-only filesystem, all Linux capabilities
  dropped, `no-new-privileges`. Explain what each one prevents.

**Done when**
- [ ] Both agents complete an allowed action, and are clearly refused a forbidden one
- [ ] From inside the agent container I can show that the signing key and the person's
      credential are not there

### Stage 4: Kubernetes, on minikube

My laptop has 8 GB of memory, so use one node. NetworkPolicy is enforced only with a
network plugin that supports it: `minikube start --cni=calico`.

- Plain YAML, no Helm. Deployments, Services, probes and resource limits.
- One broker replica with a persistent volume, because SQLite is a single file.
- Signing key in a Secret mounted only in the broker. Explain why base64 is not encryption.
- The same container hardening as stage 3, through `securityContext`.
- NetworkPolicy: companies accept traffic only from the broker. Agents may reach only the
  broker, DNS, and the public internet on port 443 for Gemini. NetworkPolicy cannot filter
  by domain name, so document that gap.

**Done when**
- [ ] The stage 2 demo works in the cluster
- [ ] An agent calling a company directly is blocked, and we proved that the policy is the
      reason by testing with and without it

### Stage 5: try to break it

Test only this project, on my machine. For each attempt write down the expected result, the
actual result and the reason, in `docs/findings.md`.

1. Expired, forged and edited mandates
2. An action that was not allowed
3. An agent that bypasses the broker
4. An agent that tries to issue or extend its own mandate
5. Text hidden in a company response that tells the agent to do something else
6. A mandate stolen by another agent. I expect this one to **succeed**, because whoever
   holds the token can use it. Explain it, then discuss possible fixes
7. An action that is allowed by the mandate but is not what the person meant. The broker
   cannot catch this one. It is the open question of the project

Do not hide failures. They are the interesting part.

**Done when**
- [ ] `docs/findings.md` covers all seven, including what we did not solve

## Suggested layout

```
cmd/broker/          cmd/company/
internal/mandate/    # the core: issue, verify, revoke
internal/store/      internal/audit/
agents/              # Python
deploy/compose/      deploy/k8s/
scripts/             docs/decisions.md      docs/findings.md
```

## Out of scope

Real companies, real people or real personal data, payments, a full OAuth server, user
interface, cloud deployment, Helm, service mesh, high availability.

## Git and secrets

- Small commits with clear messages. Ask me before every commit and push.
- Before the first commit, add a `.gitignore` covering keys, `.env` and database files.
- Keys are generated locally by a script and never committed.

## README must include

What it does and for whom, a diagram, how to run the demo, key decisions and tradeoffs, what
it does **not** solve, and an honest note that Kubernetes is not needed at this size and is
here to demonstrate isolation.
