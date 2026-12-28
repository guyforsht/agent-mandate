# Agent Mandate (project name: Sayag)

A layer that sits between a person's AI agent and companies. The person gives the agent a
signed mandate: which actions, at which companies, and until when. The layer checks every
request against the mandate, and the person can revoke it once, for every company.

Code, comments, commit messages, docs and pull requests are in English.

This is a learning and portfolio project, not a product. Similar protocols and products
already exist, so never describe it as new or first. All companies, people and data in it are
fictional.

The five original stages are done. Work now is new features, fixes and experiments.
`README.md` describes what exists, and `docs/running.md` how to run it.

## How a change is made

1. Before a new feature, agree with me on a short design: what it does, what it does not do, and
   how it can fail. A small fix does not need this.
2. Work on a separate branch, never directly on `main`. One topic per branch, in small commits
   with clear messages.
3. For a real design decision, compare the options and the tradeoff first. Record the choice in
   `docs/decisions.md` in a few lines, with its price.
4. Never say that something works unless you ran it, and say what you did not run.
5. Commit and push to that branch without asking. Open a pull request that says what changed,
   why, and what was tested.
6. **Merge only with my approval**, for each pull request.
7. Update the docs in the same pull request: `README.md` and `docs/running.md` if behavior or commands changed, and
   `docs/decisions.md` if a decision was made.

Ask me before you:

- add an external service, or do anything that costs money. This includes every run that calls
  the real Gemini API. The tests use a fake model.
- add a dependency. The default is the standard library, in Go and in Python.
- add a feature that I did not ask for.
- delete a database or a Docker volume, except the ones that `scripts/demo.sh` creates for itself.

## Architecture

```
person --(issue / revoke / approve)--> authority
agent  --(request + mandate + proof)--> broker --(only if allowed)--> company-a or company-b
broker --(revoked? ask the person)--> authority --(signed approval)--> broker
```

| Path | What is in it |
| --- | --- |
| `internal/mandate/` | The core: issue, sign, verify and decide. `Check` runs every check on a request |
| `internal/proof/` | The agent's signature on one request. Used by the broker and by `agentsign` |
| `internal/approval/` | The signed yes of a person to one request |
| `internal/authority/` | The handlers of the authority: issue, revoke, ask the person. The only package that signs for people |
| `internal/link/` | What the broker and the authority send each other |
| `internal/web/` | HTTP code that both services use |
| `internal/terminal/` | What the terminal programs of a person share, and how they show text of others |
| `internal/keyfile/` | Creates and loads the keys |
| `internal/form/`, `companies/` | The form of each company: its actions, the details of each one, and its rule |
| `internal/money/` | Amounts, always a text such as `49.90` and never a number with a fraction |
| `internal/policy/` | How the rules of a company combine with a mandate |
| `internal/store/`, `internal/audit/` | SQLite (revokes, approvals, payments, reports and events), and the audit log |
| `internal/person/` | Recognizes a person by their secret |
| `internal/detect/` | Finds signs of an attack in the log. It only reports, and never blocks |
| `cmd/authority/` | The person's side, with the signing key. For people: `GET /forms`, `POST /mandates`, `/mandates/{id}/revoke`, `/approvals/{id}/approve` or `/refuse`, `GET /approvals`, and the reports about blocked requests: `GET /reports`, `POST /reports/close` or `/revoke`. For brokers, on another port: `POST /revocations`, `/questions`, `/attempts` |
| `cmd/broker/` | The guard, with only the public key: `POST /verify`, `/companies/{company}/actions/{action}`, `/approvals`, and `GET /alerts` |
| `cmd/company/`, `cmd/phone/`, `cmd/bank/` | The fake companies: one program that runs twice as two insurance companies, a phone company, and a bank. No real money moves |
| `cmd/agentsign/` | Runs next to an agent and signs its requests, because Python has no Ed25519 |
| `agents/` | Python agents: a scripted one, and one that uses Gemini |
| `lab/` | A local page for experiments. It holds a person's secret, so it is not part of the system |
| `deploy/`, `scripts/` | Docker Compose, Kubernetes, the demo, the tools that create a key and a secret, and `approvals`, where a person answers questions and reports, and `give`, where they choose from the forms |

- The layer stays a separate component from the agent. It must not depend on the agent's code,
  or on the agent behaving well.
- A mandate is a JWT signed with Ed25519. Its fields are in `internal/mandate/mandate.go`.
- The insurance actions are `read_claim`, `update_address` and `cancel_policy`. The list is written
  in the form of each company in `companies/`, and separately in the company, the Gemini agent and the lab, so a new action
  must be added in each. The broker and the authority have no list of their own: they read the forms.

## Decisions: allow, needs approval, deny

Every request ends in exactly one of three outcomes:

| Outcome | Meaning |
| --- | --- |
| allow | The request is forwarded to the company |
| needs approval | Nothing is forwarded unless the person approves |
| deny | Nothing is forwarded |

The mandate and the form of the company are both checked, and the stricter answer wins. There is one form for each
company, in `companies/`. A company or an action without a form is denied. A mandate cannot skip the approval step. An action with
free text can never be `allow`. A missing or damaged form stops the broker and the authority from starting.

The authority signs the approval, and the broker sends the request, exactly as the person saw it, once. No answer within an
hour is a no.

## Security rules that must always hold

- **Decisions are made in code, never by a model.**
- **Deny by default.** A missing, unreadable or unknown value means "no".
- **Any failure blocks the request.** If the broker cannot check revocation or cannot save the
  decision in the log, it denies. The one exception is a revoke: once saved, it holds even if the
  log fails.
- The verifier accepts only `EdDSA` and always uses our own key. It never trusts an algorithm or
  a key named in the token.
- The agent's public key is taken from the verified mandate, never from the proof. A mandate without a key
  is denied, and a proof works once.
- A person agrees to the text of an action, and not to its name. The mandate has a fingerprint of it, and a different one is denied.
- A payment without a limit and a total in the mandate is denied. The limit of the person for one payment can be lower than the one of the company, and never higher.
- A target (to whom or to where something goes) that is not in the list of the mandate always waits for the person, with a warning that the authority writes. No list is a no.
- A payment is checked against the total and saved in one step, before it is sent. It is given back only after a clear no (4xx) from the company.
- After a payment with no clear answer, the next one of that action waits for the person.
- The customer is taken from the verified mandate, never from what the agent wrote.
- Issuing, revoking and approving need the person's credential, which the agent must never have.
  An agent can never approve its own request.
- The broker never has the signing key. Only the authority signs, and it checks a question of the broker again.
- Every signed text has a type with a version, and only the expected type is accepted.
- The agent never has the signing key, and the model never sees the mandate or the agent's key.
- Companies are reachable only from the broker.
- A report says "your agent" only about requests that the agent signed, and never shows text that the agent wrote. A report that
  fails never changes a decision.
- A company sees only its own alerts, and never who the person is.
- Agent containers stay locked down: non-root user, read-only filesystem, no capabilities,
  `no-new-privileges`.
- Every decision is logged with time, mandate id, action, company, result and reason.
  Never log a token or a secret.

## Tests

```bash
go test ./...
go vet ./...
gofmt -l .                                # must print nothing
python3 -m unittest discover agents
python3 -m unittest discover lab
./scripts/demo.sh                         # needs Docker; run it when the broker, company or deploy changes
```

- Every new behavior has a test, including the ways it can fail. Prefer table-driven tests in Go.
- **Every security fix comes with a test that failed before the fix.** Run the test without the
  fix, see it fail, and say so in the pull request.
- Never delete, skip or weaken a test to make it pass.

## Experiments

The published experiments are a record, so **do not change them or their results**: the seven
attempts in `docs/findings.md`, their summary in `README.md`, and the runs in `data/lab.db`.

- A new run is a new, dated section in `docs/findings.md`, even when it repeats an old scenario or
  shows that an old problem is fixed.
- Before the first run, write down the setup, the expected result and what counts as wrong.
- Changing the Gemini agent's instructions, tools or model makes new runs hard to compare with old
  ones. Say so next to the results.
- Report failures and small samples honestly. They are the interesting part.
- Attack only this project, on my computer or in a development container.

## Secrets and data

- Never commit keys, secrets, `.env` or database files. `.gitignore` covers them; check
  `git status` before each commit.
- Never print the contents of `keys/`, `secrets/` or `.env`, in a terminal or in a message.
- Keys are generated locally by `scripts/genkey`, `scripts/addperson`, `scripts/addagent` and
  `scripts/addcompany`.

## Out of scope unless I ask

Real companies, real people or real personal data, real payments, a full OAuth server, a user interface
beyond the lab, cloud deployment, Helm, service mesh, high availability.
