# Three flaws, and what they taught us

On 2026-12-26 we attacked our own system and found nine flaws ([findings.md](findings.md), attempt 8). These are the three worst.
In all three **the check of the mandate was right, and the system around it was not.**

All three are fixed. On 2026-12-27 we took each fix out again in a separate copy, and each flaw came back. The names in the first
row are from [CWE](https://cwe.mitre.org), a public list of kinds of weaknesses. The choice of kind is ours.

| | 1. A revoke that came too late | 2. One company acts at another | 3. A database that forgot |
| --- | --- | --- | --- |
| Kind | CWE-367, time of check and time of use | CWE-306, no authentication for a critical function | CWE-636, not failing securely |
| Attacker | An agent with a real mandate | A company, or whoever broke into it | A fault, or someone who can write to the database file |
| Damage | An action after the person said stop | Any action for any customer of the other company | Every revoked mandate works again, until it expires |
| Fix | Read everything first, then check | A separate network for each company | Do not start with an empty file |
| Test | `TestRevokedWhileTheBodyArrives` | `scripts/demo.sh` | `TestEmptyDatabase` |

## 1. A revoke that came too late

**The flaw.** The broker checked the mandate, and only then read the body of the request. The sender decides how slowly a body arrives.

**The attack.**

1. The agent sends the headers of a request and the first letter of the body, and waits.
2. The broker checks the mandate. It is fine. Now the broker waits for the rest.
3. Dana revokes the mandate, and is told that the revoke was recorded.
4. The agent sends the rest. The broker sends the request to the company.

**The damage.** The answer was 200 after the revoke. The agent could keep a request open and use it later, so the one button that must
always work did not. There was also no time limit on a slow request, so nothing on the broker's side ended the wait.

**The fix.** The whole request is read before the first check (`handleForward` in `cmd/broker/forward.go`), and it must arrive within 10
seconds. Later the agent's signature was added. It covers the body, so today the check cannot even start without the whole body.

**The proof.** Without the fix, the test says: `got 200 {"claim":"in review"}, want 403 with "mandate revoked"`.

**What is left.** There is always a moment between the last check and the sending. It is now very short, and the agent does not control it.

**The lesson.** A check is true only for the moment when it was made. Ask who controls the time between the check and the action.

## 2. One company acts at another

**The flaw.** The companies do not check mandates. They trust whoever reaches them, so only the broker may reach them. But both
companies were in one Docker network with the broker, so they could also reach each other.

**The attack.** One request from the network of company-a, with no mandate:

```text
POST http://company-b:8080/customers/dana/actions/cancel_policy
{"company":"company-b","customer":"dana","policy":"cancelled"}
```

**The damage.** company-a could read and change every customer of company-b. The broker did not see the request, so
there was no decision, no question to dana and no line in the audit log.

**The fix.** Each company has its own network with the broker (`deploy/compose/compose.yaml`). The price is a new network for
each new company.

**The proof.** We ran the two versions of the Compose file with the same company program. With the old file the policy was cancelled. With
the new one the name `company-b` does not exist there: `wget: bad address 'company-b:8080'`. `scripts/demo.sh` checks this
each time it runs. It has to be run by hand, and it is not part of the tests on GitHub.

**What is left.** The network is still the only protection. In Kubernetes the rules accept only the broker, and a pod with the labels of a
company could not reach the others there (attempt 16). The better fix is that a company recognizes the broker by a certificate. It is not built.

**The lesson.** We asked "can the agent reach a company?" and forgot to ask "who else can?".

## 3. A database that forgot

**The flaw.** The list of revokes is in one SQLite file. For SQLite an empty file is a good, new database. So when the file was cut to 0
bytes, the broker started with an empty list and no warning.

**The attack.** It does not need a clever attacker. A copy that failed can leave an empty file. We cut the file ourselves.

1. Dana revokes a mandate.
2. The file becomes empty, and the broker starts again.
3. The agent uses the revoked mandate, and it works.

**The damage.** Every revoke is forgotten, for every person, and nobody is told. The audit log is in the same file, so it is lost too.
A mandate lives for 30 days at most, so that is how long the damage can last.

**The fix.** The broker does not start with an empty file (`Start` in `internal/store/start.go`). A person has to restore the file, or
delete it on purpose.

**The proof.** Without the fix, the test says: `an empty database was accepted`.

**What is left.** A **missing** file still makes a new database, because the first start looks the same. The broker only writes a line about it. An
**old** backup also forgets the newest revokes, and nothing notices.

**The lesson.** "Deny when the check fails" was already a rule here, and it was not enough. The check did not fail. It gave a wrong
answer from missing data.
