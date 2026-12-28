# Threat model

What Sayag protects, from whom, and what it does not stop. Written on 2026-12-27, for the code of commit `8bc0344`.
The alerts for companies (`GET /alerts`) were added on the same day: P7, T15, N10 and point 4 in section 6. So was the split of signing from
checking: section 2, T16, T17, N2, N11 and N12. The list of targets was added on 2026-12-28: T23 and N14, and later that day N15.

It is for a company that thinks about putting this guard in front of its service, and for anyone who reviews the project. **This
is a learning project, and it is not ready for real customers.** The reasons are in [section 5](#5-what-is-not-solved).

The guard is called the **broker** in the code, and the program that signs mandates is the **authority**. How it works is in [design.md](design.md). Three of the flaws that we found
in it, with the attack and the fix, are in [three-flaws.md](three-flaws.md).

## 1. What we protect

| | What | If it fails |
| --- | --- | --- |
| P1 | **Actions at a company.** Nothing is done that the person did not allow | A cancelled policy, a changed address, a payment |
| P2 | **The customer's data** at a company | A stranger reads a claim |
| P3 | **The power to stop.** A revoke works at once, everywhere | A stolen or wrong mandate keeps working |
| P4 | **The signing key and the secrets of people** | Anyone can write a mandate for anyone |
| P5 | **The audit log** | Nobody knows what happened |
| P6 | **The service itself** | Every agent stops, because a check that cannot be done is a no |
| P7 | **The alerts of a company, and the secret that opens them** | A stranger learns when the company is attacked, but gets no name of a customer. The secret opens nothing else |

## 2. Where trust changes

```mermaid
flowchart LR
    person([Person])
    subgraph untrusted [Not trusted]
        agent([Agent and its model])
    end
    subgraph trusted [Trusted completely]
        authority[Authority<br/>signing key, revokes]
    end
    subgraph half [Trusted only for what happens at the companies]
        broker[Broker<br/>public key]
    end
    subgraph own [Trusted only for its own customers]
        a[company-a]
        b[company-b]
    end
    person -- "1: secret" --> authority
    broker <-- "4: private network" --> authority
    agent -- "2: mandate and signature" --> broker
    broker -- "3: private network" --> a
    broker -- "3: private network" --> b
```

1. **Person to authority.** Whoever has the secret is the person.
2. **Agent to broker.** Nothing that the agent says is believed. The customer, the agent's key and the permissions come from the signed mandate.
3. **Broker to company.** The company checks nothing and does what it is asked, so the network is the only protection here. In the
   other direction, the broker shows the person only words that it knows. It passes a company's answer to the agent without judging it,
   so hidden text can reach the agent (A1).
4. **Broker and authority.** The authority believes the broker only about the claim. The rest of a question comes from the request that the
   agent signed. The broker believes a yes only with the signature of the authority. The answer about a revoke has no signature, so there the
   private network is the only protection (N11).

### If a company runs the broker

A natural product is a guard that a company puts at its own entrance, while the person decides what their agent may do there. Who runs
which part is not decided, see [design.md](design.md#not-decided-yet). It changes who has to trust whom. Until 2026-12-27 one program did
two jobs: it signed mandates for people, and it checked them. Now a separate program signs. **Both still run here, on one computer, with one
broker for the two companies.**

| | Before: one program with both jobs | Now: the company could run only the check |
| --- | --- | --- |
| Can the company write a mandate that the person never gave? | **Yes.** It has the signing key | No. It has only the public key |
| Can it answer "yes" in the person's name? | **Yes.** It controls the approvals and the log | No. The authority signs the answer, and asks only about a request that the agent signed |
| Can it ignore a mandate, a revoke or a "no"? | Yes | **Still yes.** It controls its own service. A signed mandate only helps to show later what was allowed |
| Does one revoke stop the agent everywhere? | No. Each company has its own list | Yes, for honest guards. All of them would ask one authority |
| What must the company trust? | Only itself | The authority: that it knows who the person is, and signs only what they chose |
| What must the person trust? | The company, for everything | The company for its own service, and the authority for the rest |

So the guard protects **the company from agents, and the person from their own agent**. It does not protect the person from the company that runs
it. If both sides have to rely on the mandate, the company must not hold the key that signs it.

## 3. Who attacks

| | Attacker | What they have |
| --- | --- | --- |
| A1 | **A tricked agent.** Hidden text or a mistake makes it ask for the wrong thing | A real mandate and a real key |
| A2 | **A stranger** | Access to the broker's address, and nothing else |
| A3 | **A thief on the way** | A copy of a mandate or of whole requests |
| A4 | **Whoever broke into the agent's container** | The mandate and the agent's key |
| A5 | **A dishonest company,** or one that was broken into | Its own network with the broker, its answers, and the secret for its own alerts |
| A6 | **Another customer** | Their own secret and mandates |

**Not covered:** someone who controls the authority or the person's computer, whoever manages the Docker host or the Kubernetes
cluster, and an attack through a library or a base image that we use. The [lab](../lab) is also left out: it is a tool for experiments that
holds a person's secret, and a company would not get it. We assume that Ed25519 and SHA-256 are not broken.

## 4. The threats, and what stops them

The type is from STRIDE: **S**poofing, **T**ampering, **R**epudiation, **I**nformation disclosure, **D**enial of service,
**E**levation of privilege. "Attempt" is a section in [findings.md](findings.md), and names that start with `Test` are tests in the code.

| # | Threat | Who | Type | What stops it | Checked in |
| --- | --- | --- | --- | --- | --- |
| T1 | Writes or edits a mandate | A2 to A4 | S, E | Only our key and only `EdDSA` are accepted, whatever the token says | Attempts 1, 8 and 14, `TestVerify` |
| T2 | Asks for an action outside the mandate | A1, A4 | E | Denied by default. The mandate and the policy must both allow it | Attempts 2 and 14, `TestDecide` |
| T3 | Uses a copy of a mandate | A3 | S | Every request is signed with the agent's key | Attempt 11, `TestStolenMandateAloneIsDenied` |
| T4 | Sends a recorded request again, or changes it | A3 | S, T | The signature covers the method, the address, the body and the mandate. It works once, for a minute | Attempt 11, `TestRecordedRequest` |
| T5 | Asks about another customer | A1, A4, A6 | I, E | The customer is the one in the mandate | `TestCustomerComesFromTheMandate` |
| T6 | Gives itself a mandate, or approves its own request | A1, A4 | E | Both need the person's secret, which the agent does not have | Attempts 4 and 8, `TestWhoMayAnswer` |
| T7 | Hides a second action in an allowed one | A1, A4 | T, E | Only the exact details of the action are accepted | Attempt 8, `TestExtraDetailsAreDenied` |
| T8 | Goes to a company without the guard | A1, A4 | E | Separate networks, and network rules in Kubernetes | Attempts 3, 14, 15 and 16, `scripts/demo.sh` |
| T9 | One company acts at another | A5 | E | Each company has its own network with the broker | Attempt 8, `scripts/demo.sh`, in Docker only |
| T10 | Writes to the person through the claim, to get a yes | A5 | S | The broker shows only three known words | `TestReadClaim` |
| T11 | Uses a mandate after a revoke | A1, A3, A4 | E | The list is checked on every request, after all of it has arrived. No answer from the database is a no | Attempts 6 and 8, `TestRevokedWhileTheBodyArrives`, `TestDatabaseIsDown` |
| T12 | Revokes or approves for someone else | A6 | S, D | A revoke counts only for the person who gave the mandate. An approval is found only for its own person | Attempt 8, `TestRevoke`, `TestWhoMayAnswer` |
| T13 | Acts without a trace | A1, A4 | R | No log line, no action | `TestLogIsDown`, `TestLogIsDownWhenAsking` |
| T14 | Fills the log, or asks the person until they give up | A1, A2, A4 | D | A limit for each address, time limits, and 5 questions an hour for each mandate. **Only slows it down,** see N6 | Attempt 8, `TestLimit`, `TestAgentCannotFloodThePerson` |
| T15 | Learns from the alerts about another company, or who the person is | A5 | I | The company is known only from its secret. An alert has no person and no mandate id, and the name of a mandate is different at each company. **The times can still be compared** | `TestCompanySeesOnlyItsOwnAlerts`, `TestWhoMayReadAlerts` |
| T16 | Uses the broker to write a mandate or a yes | A5, or whoever broke into the broker | S, E | The broker has only the public key. The authority reads the company and the action from the signed request, and not from the broker | `TestDishonestBrokerCannotInventAQuestion`, `TestBrokerDoesNotContainTheAuthority`, `scripts/demo.sh` |
| T17 | Uses one signed text as another, or a yes twice | A3 to A5 | S, E | A type with a version in each signed text. A yes works once, for a minute | `TestVerifyOnlyMandates`, `TestVerifyRejects`, `TestApprovalWorksOnce` |
| T18 | Blames an honest agent in a report to its person, or writes to the person through the name of an action | A1, A3 to A5 | S | The authority checks the signature of the agent itself, and each request counts once, by its whole proof. Only names from the form of the company are shown. **A company can still lie about the result, or hide a report** | `TestThiefIsNotReportedAsTheAgent`, `TestDishonestBrokerCannotBlameTheAgent`, `TestReportHasNoTextOfTheAgent`, `TestSameProofIDDoesNotHideARequest` |
| T19 | Changes what an action does after the person agreed, and keeps its name | A5 | T, E | The mandate has a fingerprint of the text that the person read. It is compared with the form on every request, and again after a yes. **A company that does not change its text is not noticed,** see N7 | `TestFormChangesAfterSigning`, `TestApprovalIsNotEnough`, `TestSignsOnlyWhatWasRead` |
| T20 | Pays more than the person allowed, with a strange amount or with two amounts in one request | A1, A4 | T, E | An amount has one way to write it, and it is read from the same text that the company receives. The currency is in the form, and the agent does not send it. No limit in the mandate means no payment. The authority checks it again | `TestPayments`, `TestAmount`, `TestAuthorityChecksTheAmountAgain` |
| T21 | Splits a large payment into many small ones | A1 | E | A total in the mandate: over the part that the agent may pay alone the person is asked, and over the whole it is denied | `TestSplitPayments`, `TestApprovalsAndTheTotal` |
| T22 | Sends many payments at the same moment, when there is money for one | A1 | E | The sum and the new payment are in one transaction, before the payment is sent | `TestPaymentsTogether`, `TestPayTogether` |
| T23 | Swaps the target. A stranger tells the agent that an account or an address changed, and the agent believes it | A1 | T, I | The mandate lists the targets that the person knows. For any other one the person is asked, and the authority writes the warning from the signed mandate. **The person can still say yes** | `TestStrangerChangesTheTarget`, `TestBrokerCannotHideTheWarning`, `scripts/demo.sh` |

**The checker and the builder are the same.** We wrote the attacks and the fixes, so there may be flaws that we did not think of.
No outside person tested it.

## 5. What is not solved

The order is our opinion of the risk **if this were used with real customers**. It is not a measurement.

| # | What can happen | Risk | What limits it today | What would fix it |
| --- | --- | --- | --- | --- |
| N1 | **A stolen personal secret.** The thief issues mandates and approves requests as that person | High | It is random, and the authority stores only a hash | Passkeys |
| N2 | **The broker is broken into.** The attacker can do anything at the companies behind it, ignore a revoke, lie about the claim, and change its log. They cannot write a mandate or a yes | High | Non-root user, an image with no shell, read-only files and no capabilities | A guard for each company, so that only one company is hurt |
| N3 | **There is no HTTPS.** Someone on the way reads claims, mandates and also the person's secret. They can also stop a request, and send it first | High | The broker's port is open only on this computer | HTTPS |
| N4 | **An agent that was broken into (A4) is the agent.** It can do what the mandate allows | Medium | Few actions, a short life, a yes for sensitive actions, and one revoke | Nothing fixes it completely |
| N5 | **Allowed, but not what the person meant** (A1) | Medium | A yes for sensitive actions. A person can approve without reading | An open question, see [design.md](design.md#12-open-questions) |
| N6 | **The disk fills up.** Then everyone is denied, and a revoke cannot be saved | Medium | About 2 log lines a second for each address | Move old log lines out, and warn before the disk is full |
| N7 | **The company lies.** It says that a claim is closed, or does something else than it was asked | Medium | The log says what was allowed. For an approved request, also the status that the company answered | A signed answer. It proves what was said, not that it is true |
| N8 | **Data leaves through the Gemini agent,** to any site on port 443, or hidden in DNS questions | Medium | The agent knows only what its mandate lets it read | A proxy that allows only known names |
| N9 | **An old backup of the database** forgets the revokes that came after it | Medium | An empty file stops the broker. An old one does not | Save revokes in a second place |
| N10 | **A company is not told at the moment of an attack,** and a slow or careful attacker gives no alert at all | Medium | A company can ask for its alerts from the last 24 hours. They find a proof that was used again, a mandate without the agent's key, and 5 denials in 10 minutes. The person gets a report if `scripts/approvals` is open | Send alerts out, and measure the numbers on real agents |
| N11 | **The authority is broken into, or someone answers in its place.** The first can write any mandate. The second can say "not revoked" | High | Agents and companies cannot reach it, and its container has read-only files and no capabilities. The answer about a revoke is not signed | Keep the key in a KMS, and certificates between the two programs |
| N12 | **The authority stops, or is slow.** Then every request is denied, at every company | Medium | Nothing. It is the price of a revoke that works at once | More than one authority with a shared database |
| N13 | **The total is smaller than it looks.** It is for one mandate and one company. Two mandates that work are two totals, and a lost database of the broker starts from zero | Medium | The program that gives a mandate says so, and names the mandate that was there before. The broker writes a line when it starts with a new database | A total for the person, counted at the authority |
| N14 | **A false target that the person listed.** The stranger reached the person before the mandate, or broke into the real email account. Then nothing is asked | Medium | The person sees the list before they sign. For money, the limit and the total | A check of the name of the owner at the bank |
| N15 | **A payment is done twice.** The company paid but its answer was lost, and the agent sends it again | Low | The next payment of this action waits for the person, with a warning. Nothing stops a person who says yes without checking | The company gets an id for each payment, and refuses one that it knows |

Smaller limits, in no order:

- **The list of targets is not secret.** Whoever holds the mandate can read it.
- **A street address is not a target.** It is free text, so the person is asked and gets no warning that it is new.
- **A question reaches the person only on this computer.** If the terminal program is closed, nobody is told, and the request ends as a no.
- **The claim is the only fact that the question checks.** A new address with no city looks fine to the broker.
- **The log shows what the broker decided,** not whether the company carried it out, and not the details, such as the new address.
- **A misspelled id is not reported.** The answer to a revoke is "revoke recorded", even if there is no mandate with this id.
- **A Kubernetes Secret is not encrypted by base64.** Whoever may read Secrets in the cluster can read the signing key.

## 6. What a company would have to do

The guard protects a company only if these are true. The first one matters most, because the company itself does not check mandates.

1. **No way around.** The service for agents accepts connections only from the broker. Test it: a request from any other place must fail.
2. **The right rules.** In the form of the company, an action that cannot be undone needs `ask`. An action that is not there is denied. An
   action with free text cannot be `allow`, because no code can check what a text means.
3. **A safe database at the authority.** Its list of revokes must not be lost, and a restore from a backup must not bring back an old list.
4. **Someone asks for the alerts.** The broker does not send them, so the company has to ask `GET /alerts` often, with a secret of its own.
   The first two kinds may mean that a mandate or a request was copied, and the agent may be honest. An error in an agent can look
   like an attack. An empty list means that nothing was found, and not that nothing happened. See [running.md](running.md#see-the-alerts-of-a-company).

## 7. When to update this

When there is a new action, a new part, a new connection between parts, or a new attempt in [findings.md](findings.md). For each
one, ask the same four questions: what are we building, what can go wrong, what do we do about it, and did we do it well?
