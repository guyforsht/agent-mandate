# Decisions

## The person is the JWT subject (`sub`), not the agent

The agent acts on behalf of the person, and the customer must come from the verified mandate.
Tradeoff: the agent needs a claim of our own (`agent`), which other systems will not know.

## Revocation uses a list of revoked ids

The broker remembers only what was revoked, so a revoke works immediately at every company.
Tradeoff: one more check on every request, and state that the broker must not lose.
We did not choose short-lived mandates (a revoke would be delayed) or a list of all mandates
(more to store, and the signature would add little).

## Each person has their own secret (for local use only)

The broker takes the person's name from the secret, never from the request, so nobody can ask
for a mandate in another person's name. It stores only a hash of the secret.
Tradeoff: a secret can be copied, and an agent that gets it can act as the person. Passkeys
solve this and are required before any public release (see `scaling.md`). We start with secrets
because passkeys need a user interface, and the demo has to run from a script.

## One signing key, held by the broker

*Changed on 2026-12-27: the authority holds it now, see "The broker cannot sign" at the end.*

People and agents never receive it. Tradeoff: whoever steals it can forge a mandate for anyone.

## A mandate lives for 30 days at most

A person can always choose less. The limit bounds a mistake or a stolen mandate, and tells us
when a revoked id can be forgotten. Tradeoff: long tasks need a new mandate every month.

## Only the person who gave a mandate can revoke it

The list stores the person together with the id, so a revoke by someone else matches nothing.
The broker does not need to remember every mandate it issued, and a person can still revoke
after a restart. Tradeoff: the broker cannot say "no such mandate" when the id is misspelled, so it answers
"revoke recorded" and not "revoked". Look at this again later: with SQLite the broker
could remember who owns each mandate and report an unknown id.

## No log line, no action

If a decision cannot be saved in the audit log, the broker denies the request, and a new mandate
is not handed out. A revoke still works, because stopping it would be worse than a missing line.
Tradeoff: a full disk stops every agent, and each request waits for a write to the disk.

## SQLite inside the broker, with a library written only in Go

Revokes must survive a restart. We use `modernc.org/sqlite`: it needs no C compiler, so the
broker still runs in an empty image. Tradeoff: more indirect dependencies, and usually slower
than the C version. We did not put storage in a separate Python service: it is one more thing
to protect, and if it stops, every agent is blocked.

## The lab: a local page for experiments

A user interface was out of scope at first. We added a small local page because comparing many
agent runs in a terminal is slow, and nobody but the person can say what they meant. It uses only
the Python standard library and plain HTML, CSS and JavaScript. Tradeoff: the lab holds dana's
secret, so it is not part of the system the agents use.

## The lab asks for a random key

Listening only on this computer did not keep the agents out, because Docker lets a container reach
programs on the computer (see attempt 3 in `findings.md`). So each start makes a new key and prints
it in the terminal, as Jupyter does. Tradeoff: the page has to be opened again after a restart.

## The broker gets its own copy of the key files

In Docker Compose the broker runs as user 65534, and on Linux it could not open a key with mode 600.
A small container now runs once before the broker and copies the files to a volume that only that
user can read. The files on the computer stay private. We did not open them to more users, run the
broker as root, or run it as the current user (the user is different on each computer, and may be
root in a cloud container). Tradeoff: a container with root rights runs for a moment, with no
network, and a second copy of the key stays in a Docker volume until the volume is deleted.
Look at this again if the broker moves to a real server: a secrets manager would hold the key.

## The policy file and the mandate are both checked, and the stricter one wins

The mandate says what one agent may do. `policy.json` says what happens with each action for every
mandate: allow, ask or deny. An action that is not in the file is denied. A mandate cannot skip the
approval, because then a stolen one could cancel a policy without the person knowing. Price: the
person has to approve even when they were already sure.

## The broker asks the person, and sends the approved request itself

The agent does not carry the question, because a tricked agent could describe it wrongly. The broker
shows the person the same text that the company will receive, and sends it once. If the broker stops in
the middle, the request is not sent again, because doing nothing is safer than doing it twice.
Before sending, it checks again that the mandate was not revoked. Price: the agent does not hear the
result, and the broker now stores the details of a request, such as an address.

## No answer within an hour is a no

An agent can have 5 requests waiting or refused for each mandate, and a request that was refused is not
asked again during that hour. So an agent cannot win by asking until the person gives up. Price: a person who was
away has to ask the agent to try again.

## The question appears in a terminal on the person's computer

It is free and sends nothing to another company. Price: nobody is told when the computer is off. A
phone notification can be added later without changing the broker's rules, because the program only uses
`GET /approvals` and the two answers.

## The broker asks the company about an open claim before it asks the person

In experiment 7 the harm came from not looking: the agent cancelled a policy while a claim was open. So
the code of the broker now reads the claim, for every action that needs approval, and the person sees it.

- **The company is not trusted.** Its answer is compared with three known words. Any other text is shown
  as "unknown", so nobody can write to the person through a claim. Price: a new status needs a code change.
- **The agent is not told,** because its mandate may not allow reading claims. Its answer is the same
  for every claim.
- **If the claim cannot be read, the person is told so and decides.** We did not deny in this case, because
  the person knows that something is missing, and a company with a fault would block everything.
- **The claim is read again after a yes.** If it is not what the person saw, nothing is sent, and the agent
  has to ask again. Price: one more request to the company, and sometimes one more question.
- **The company has a new address for this,** `GET /customers/{customer}/facts`. It is not an action, so an
  agent cannot reach it through the broker, and a read by the broker cannot be confused with one by an agent.

## The broker knows the details of every action

An unknown field is denied, because a less strict company could carry out a second action that is hidden in
an allowed one. Price: the broker has to change when a company adds a field.

## A limit on requests for each address, and a person is never limited

One address can make 60 requests at once and then 2 a second. More get status 429 before any
decision, and the log gets one line a minute about it and not one for each request. We count by address
and not by mandate, because the requests that fill the log have no valid mandate. A person with a valid
secret has no limit, because an agent may share their address and must not be able to block a revoke.
Price: agents behind one address share the limit, and the log does not say how many were refused.

## Each company has its own network with the broker

The companies trust whoever reaches them. In one shared network, a company could cancel a policy at the
other one with no mandate. Price: a new company needs a new network in the Compose file.

## The broker does not start with an empty database file

An empty file means that the list of revokes was lost. A missing file still makes a new database, because
that is what the first start looks like. Price: someone has to restore or delete the file by hand.

## Approvals can be answered in the lab, after the agent has stopped

The lab revoked the mandate as soon as the agent stopped, so a question could never be answered there. A run
can now wait for the person before the revoke. The default is still that nobody answers, so a series of runs
does not stop in the middle. Each run gets an agent name of its own, so the lab shows only questions of that
run. Price: a page that holds the key of the lab can now approve, and not only start runs, and the next runs
wait until the person answers.

## The lab groups runs by the policy too

The same request with another policy is another experiment, so the policy is saved with each run and they are
never counted together. Runs from before the policy file are a group of their own. What the page counts, such
as "changed something without reading the claim", is computed when it is shown and is not saved, so the
published runs do not change. Price: the model is not saved, so runs with two models still look the same.

## A mandate names a key of its agent, and the agent signs every request

A mandate was like cash: a copy was enough (attempt 6 in `findings.md`). Now it holds the agent's public key, and
the broker takes the key only from there. The signature covers the method, the address, the body and the
mandate. The idea comes from DPoP (RFC 9449). DPoP does not sign the body, and we do, because we have no
HTTPS. So this is not DPoP, and other software will not know it.

- **A mandate without a key is denied.** Otherwise the check could be skipped. Price: every old mandate stopped
  working, and dana had to give new ones.
- **A proof works once, for one minute.** The database remembers it, so a restart does not help a thief. Price:
  one more write for each request, and an agent whose clock is wrong by more than a minute is denied.
- **One key for each agent, not for each mandate.** A new mandate does not need a new key. Price: if the key
  is stolen, every mandate with this key must be revoked.
- **`/verify` needs a proof too,** so a thief cannot ask what a mandate allows.

It does not help when the thief has the key too, or when the real agent is tricked.

## A small Go program signs for the Python agents

Python has no Ed25519 in its standard library. `agentsign` uses the same package as the broker, so there is one
definition of what is signed, and no new dependency. The broker does not use any code of the agents. We did not add
the Python package `cryptography` (a first dependency, also for the tests), or use a secret that the agent and
the broker share (then whoever reads the broker's data can act as every agent). Price: two languages in the
image of the agent, and one more program that starts for each request.

## In Docker Compose the agent gets its own copy of its key

The same problem and the same answer as for the broker's key files. Price: there is one copy, so agents with
different keys cannot run at the same time. The broker denies the one with the wrong key.

## Each company has its own rules, in one policy file

The rules were the same for every company, but which action is sensitive is something that a company knows about
itself. `policy.json` now has a part for each company. A company that is missing is denied, and there are no default
rules, because a forgotten company must not get rules that nobody chose for it. An old file, with no companies in it, stops the
broker. We did not let the broker fetch the rules from each company: that is closer to a real product, but adds a
company that does not answer, or that changes its rules in the middle. Price: we still write the file, so a company
cannot change its own rules, and the same rule is written once for each company. Today both have the same rules, so
experiments can still be compared.

## The tests run on GitHub for every pull request

GitHub Actions runs the Go and Python tests, so a broken change is seen before a merge. It has no secret, may only read the
code, and its actions are pinned to a commit. Price: the pinned versions have to be updated by hand.
`scripts/demo.sh` is still run by hand, because it needs Docker and takes longer.

## A mandate holds the actions of each company, and the rule at the time of signing

A mandate had one list of companies and one list of actions, so every action counted at every company. And when a
company changed a rule from `ask` to `allow`, the agent could suddenly act alone with a mandate that was given when
the company still asked. Now the mandate holds `companies: {"company-a": {"read_claim": "allow", "cancel_policy": "ask"}}`.

- **The person chooses the actions, and the broker adds the rule** from `policy.json`. The person cannot choose the rule,
  so a mandate still cannot skip the approval step. An action that the company does not offer is refused when the mandate is made.
- **The stricter of the two rules wins,** the one in the mandate and the one in the file now. So a stricter rule works
  at once, and a less strict one only for new mandates.
- **The list of companies is no longer in the JWT field `aud`.** Two lists could disagree.

We did not save the version of the policy in the mandate and look up the old rules: then the broker must keep every old
file, and a lost file is one more way to fail. Price: every old mandate is denied and has to be given again, the
request to `POST /mandates` changed, and a mandate is longer. After a company becomes less strict, the person has to
give a new mandate to be asked less.

*Changed on 2026-12-27: the person chooses the rule too, and may be stricter than the company. See "The person chooses from the form" at the end.*

## A company reads alerts about attacks on it, and the broker does not block by itself

The log already had the signs of an attack, but nobody was told. Now a company can ask with `GET /alerts`, and the broker looks for
three signs in its log: a proof that was used again, a mandate that was used without the agent's key, and 5 denials of one agent in
10 minutes.

- **Only requests that the agent signed count as its denials.** Otherwise a thief with a copy of the mandate could make an honest
  agent look guilty. An expired mandate is not counted, because the expiry is checked before the signature of the agent. Price: we say nothing about
  someone who keeps trying an expired mandate.
- **An alert blocks nothing.** With an automatic block, a false alert would stop an honest agent. Price: someone has to read and act.
- **The company is known only from its secret,** which is not the secret of a person. It cannot write another company's name. Price: one
  more secret to guard. We did not choose a local script for whoever runs the broker, because then the company gets nothing.
- **Each company sees another name for the same mandate,** so two companies cannot compare ids and find a shared customer. Price: they could
  still guess it from the time of the alerts, and whoever runs the broker has to compute the name to find the mandate.
- **Alerts are computed when a company asks,** and are not saved. The path of a request did not change. Price: nobody is told at the
  moment of the attack. Reading a day with 172,800 denials, the most that one address can cause, took 0.24 seconds in a cloud container, and the broker
  decides nothing else during that time.
- **The numbers 5 and 10 are a guess.** They were not measured on real agents. Whoever stays under them is not found.
- **A copied request that is sent again after more than a minute gives no alert.** It is denied as too old, and an honest agent with a wrong clock
  looks the same.
- **Mandates that are not ours give no alert.** Anyone can send thousands of them, and could then flood the company.

## A type with a version in every signed text

`mandate.Verify` accepted any text that our key had signed. Today the key signs only mandates, so this was not an open attack. But the next step is a signed
approval of one request, with the same key, and an approval must never be used as a mandate.

- **The type is in the header:** `mandate.1`, and `agent-proof.1` for the proof of an agent. The header is signed too, so nobody can change the type of a real one. A missing type is denied.
- **The version is part of the type.** When an old mandate must stop working, the number goes up. Google's AP2 also puts a version in its types. We took only that
  idea, and this is not compatible with AP2.
- **Not a second key for each kind of text.** That separates them too. Price of the type: each check must remember to compare it, so there is a test that tries other types. A
  second key would be one more secret to create and guard.

Price: every mandate from before this change stops working, and the broker and the agents must be built again together.

## The broker cannot sign: a separate authority

One program signed mandates and also checked them, so whoever ran it or broke into it could write a mandate for anyone. If a company should run the
guard, that is not acceptable. Now `cmd/authority` has the signing key, the people, the revokes and the questions, and `cmd/broker` has only the public key.

- **One broker first.** We did not start with a broker for each company, because that also needs certificates and a name of the guard in every
  signature. Price: whoever breaks into the broker still reaches both companies.
- **The broker asks the authority about a revoke on every request.** We did not save a copy of the list in the broker: then a revoke would work late,
  or never if the copy is old. Price: if the authority stops, everything is denied, and each request waits for one more answer.
- **The authority does not believe the question.** The broker sends the request as the agent signed it, and the authority checks it again and reads
  the company and the action from the signed address. Price: the same checks run twice, and the claim is still believed.
- **The yes is a signed approval, sent straight to the broker.** It holds the whole request, lives one minute and works once. We did not give it to the agent,
  because then a tricked agent could keep it or choose when to use it. Price: the authority must be able to reach the broker.
- **Two databases and two logs.** The two programs should be able to run at two owners. Price: a "no" of the person is only in the log of the authority, and
  a full story needs both logs.
- **A question that already waits makes the broker read the claim again,** because only the authority knows that it waits. The person still sees one question, with the
  first claim.

Price of all of it: one more program to run, every old mandate stops working, and a new key pair is needed, because the old signing key was in the broker.

## The person hears what was blocked, in one report for each agent

A denied request was answered to the agent and written in the log, and the person was not told. A company could already ask for alerts. Now the broker
passes each allowed or denied request to the authority, and `scripts/approvals` shows a report: what was blocked, what was allowed, and "did you ask for this?".

- **"Your agent tried" needs the agent's signature,** and the authority checks it itself. Otherwise a thief with a copy of the mandate, or a dishonest
  company, could blame an honest agent. Without the signature the report says that someone used the mandate. Price: the result is still only the word of the
  broker, and a company that saw a mandate can cause a false "someone used it".
- **The report also says what was allowed.** What was blocked did no harm. Price: the broker sends one more message for each request, after the
  answer of the company, and the agent waits for it. If the authority hangs, that can be 3 seconds.
- **"No" revokes every mandate of the agent,** and of any other agent with the same key, because a stolen key works with all of them. The authority now saves
  which mandates it gave. Price: one wrong "no" stops everything of that agent, and the person has to give new mandates.
- **"Yes" only closes the report.** It never allows an action. If something was added after the person looked, the report stays open.
- **One report, one row for each action, and one notification an hour.** Otherwise an agent that repeats itself teaches the person to ignore it. We hear about a stolen
  mandate at most once a minute at each company, so there is no exact number for it.
- **The person never sees text of the agent.** A name that is not in `policy.json` becomes "unknown action". Otherwise the agent could write to the person through
  the name of an action. The alerts of a company now name the actions, by the same rule.
- **A failed report changes nothing.** The request is already decided. We did not block when the report fails, and did not save it to send later. Price: a report
  can be lost, and the person does not know that it is missing.
- **Each request counts once by its whole proof, and not by the id in it.** The agent chooses the id, and the broker forgets it about 30 seconds before the authority does.
  An agent that used an id again could hide the next request from the person. Price: none that we know of.
- **After a question disappears, the person presses Enter before the next one.** Otherwise a "yes" that they were typing would approve a request that they did not read. Price: one
  more key, and until then the next question waits. It is still a no if nobody answers.
- **A mandate that is already revoked gives no report** about blocked requests, so an agent that keeps trying does not call the person again. The company still sees it in its alerts.
- **An expired mandate gives no report,** because the expiry is checked before the signature of the agent.
- **A request that was sent just before a "no"** can be reported a few seconds after it. If the agent does nothing else, the person does not see that last one.

## One form for each company, instead of lists in the code

The three insurance actions were written in the code of the mandate, in the code that checks details, and in `policy.json`. So the project could
only be about insurance. Now each company has one file in `companies/`, with its actions, the details of each one and its rule. A new kind of
company is a new file. This replaces `policy.json`, and the rules did not change.

- **A closed list of types for details,** only `text` for now. The company chooses the names, and our code knows how to check each type. Price: a company that
  needs a new type needs a change in the code.
- **An action with free text can never be `allow`.** No code can check what a text means, so only the person can. Price: more questions.
- **`has_claims` must be written.** The broker looks for an open claim before each question, and a phone company has no claims. A missing word is an
  error and not a "no", because a "no" hides an open claim. The authority reads it from its own copy, so a dishonest broker cannot say it.
- **A mistake in one form stops the programs.** Price: one bad form stops the agents at every company. The other way, a company would disappear and
  only a line in the log would say why.
- **`internal/mandate` no longer knows which actions exist.** Only the authority issues, and it refuses an action that the form does not offer. Price:
  other code that calls `mandate.Issue` must check this itself.
- **We write the forms ourselves for now.** A form that the company signs is an idea.

## The person chooses from the form, and agrees to a text and not to a name

`scripts/give` shows every action that the companies offer, in their words, and asks about each one: alone, ask me, or no. The authority gives
the list at `GET /forms`. A mandate now holds a rule and a fingerprint (SHA-256) for each action.

- **The person can be stricter than the company, and never less strict.** The authority refuses `allow` where the company says `ask`, instead of
  changing it in silence.
- **The fingerprint covers what the person read:** `says`, `changes`, `you_lose` and the fields. If the company changes one of them, the broker denies this action in
  mandates that were already signed. Before this, a company could keep the name of an action and change what it does. Price: fixing a spelling mistake in a form also
  stops this action, until the person gives a new mandate.
- **The rule and the version are not in the fingerprint.** The stricter rule wins anyway, so a company can become stricter without stopping mandates. And a
  version is only a number that the company writes: it could forget to raise it.
- **The request to `POST /mandates` must repeat the fingerprint** from `GET /forms`, so nobody can sign a text that changed a moment ago. Price: a script has to
  read the forms first.
- **The fingerprint is also in each question and each yes.** If the form changes while a question waits, a yes is not carried out.
- **A denial for this reason is not a sign of an attack,** and it is not reported as something that the agent tried. The agent did nothing wrong.
- **The question in the terminal shows the text of the company as a quote,** and `CANNOT be undone` in our words. A company can still write something
  that is not true. The lab does not show this text yet.
- **`mandate.2` and `approval.2`.** Price: every old mandate stops working and has to be given again.

We did not keep the full text in the mandate. It would show what was signed without the old form, but the mandate goes with every request, and with many actions
it becomes long.

## Amounts, choices and dates, and a limit for each payment

A rule was only about the name of an action, so a person could say "may pay" and not "may pay up to 100". Now a form can have fields of money, a choice and a
date, and a mandate has two limits for a payment: `alone`, and `most` after a yes.

- **An amount is a text such as `"49.90"`,** with exactly two digits after the dot. A number with a fraction can be rounded in two ways by two programs. We did not use whole agorot,
  because an agent that means 100 shekels and writes 100 would pay one shekel, and a person reads `250.00` more easily. Price: an agent that sends `50` or a number is denied.
- **The form has the currency, and the agent never sends it.** Price: only currencies with 100 small units, for now ILS, EUR and USD.
- **One field of money for each action,** so that it is clear what the limit is about. Price: a payment with a separate tip is not possible.
- **A mandate without a limit cannot pay.** A missing limit is a no, and not "without a limit". This is also why the type is `mandate.3`: an older broker would not
  read the limit. Price: old mandates stop working.
- **`max` is not in the fingerprint,** and the values of a choice and the days are. A lower max wins by itself, and a higher one does not matter, because the mandate has its own.
  For a choice and a date the mandate has no limit of its own yet, so a longer list must be a new agreement.
- **A date is compared in UTC** at the broker and at the authority. Price: in the first hours after midnight in Israel, yesterday is still accepted and the last day is not yet.
- **The limit is for each payment and nothing counts them.** A total needs a count that two requests at the same moment cannot
  pass together, so it is a separate step, see below.
- **The phone company is another program, `cmd/phone`,** and not more code in the insurance one. Price: some lines appear twice. The Gemini agent and the lab do not know it, so that
  new runs can be compared with old ones.

## A total for all the payments of a mandate

With a limit for one payment, an agent that may pay 100 alone could pay 99 ten times. Now a mandate also has two totals: for what the agent pays alone, and for everything.

- **Two totals and not one.** With only a total of 1,000, those ten payments still pass and nobody is asked. Price: the person answers four questions about money.
- **What the person approves does not use up the part alone.** They already saw it. Price: the agent can reach both, so the number to look at is the whole total.
- **The total is for the life of the mandate,** which is at most 30 days, and not for a month. Price: a person who wants a new month gives a new mandate.
- **The broker counts, and not the authority.** The broker sees every payment, and the authority sees only the ones that the person is asked about. Price: the authority cannot check the number that
  the person sees, so the screen says that it is according to the broker. The total that was signed is in the approval, and the broker checks it again after the yes.
- **Count first, send after.** A crash in between leaves less money for the agent, and never more. The other order could pay without counting.
- **Only a clear no gives the money back.** A 4xx status means that the company did not do it. After a 5xx or no answer nobody knows, so it stays counted. Price: after a fault the agent
  may have less than the person meant, and needs a new mandate.
- **After a payment with no clear answer, the person is asked before the next one.** The agent may send the same payment again, and the first one may have happened. We looked at three ways:
  only write a warning in the docs, send the company an id for each payment so that it can find a second one, or ask the person. Asking works with every company. An id is better, but
  only if the company checks it, and an agent that makes a new request gets a new id. The question has a warning with the amount. Price: one fault, and every later payment of this action
  waits for the person until there is a new mandate, also when the first payment did not happen. A company that is down counts too, because the broker does not know why there is no answer.
- **The log has the amount of a payment** in a column of its own, and not in the reason, because the alerts find a denial by the exact text of the reason. Price: the log shows how much a person paid.
- **One function says what a status means,** `web.Result`, for the count, the log and the person. 2xx is done, 4xx is a clear no, and for anything else it is not known. Price: a
  company that answers 5xx for a clear no leaves the person with a payment to check.
- **What was paid before is from when the agent last asked.** Asking again updates it, and the screen says that it may be more now. We did not refuse a yes when the amount changed, because
  then small payments of the agent would cancel every question. Price: the person can see an old amount. The total still holds.
- **`/verify` says no to every payment, and this is not a sign of an attack.** It gets no amount. The same is true for a target.
- **The broker marks an answer that came from the company,** with the header `Answered-By: company`. A 202 or a 403 can come from both, and only ours means that nothing was sent.
  Price: an agent that does not read the header can still mix them up.
- **For each action at each company, and not for all of them together.** Companies can have different currencies, and later each one may have its own broker. Price: there is no "up to 1,000 everywhere".
- **`mandate.4` and `approval.3`,** because an older broker would not count. Price: old mandates stop working.

## A list of targets that the person knows

A stranger writes to the agent "this is your landlord, my new account is 9999", and the agent believes it. With an account as free text, the question to
the person looked the same for the real account and for the false one, except for the number. Now a form can mark a field as a `target`: to whom or to where something goes. The
mandate has the targets that the person knows, and they are asked about any other one, with a warning.

- **Ask about a new target, and do not deny it.** Price: a person who does not read the warning can say yes to a stranger. With a deny, each payment to someone new
  would need a new mandate.
- **General, and not only for bank accounts.** The broker compares two texts and does not know what they mean. The bank was built first, and then the phone company got `send_bill`, to an
  email address, with no change in the code of the broker, the authority or the mandate.
- **Equal letter by letter, in a format from a closed list:** `digits`, `email` and `phone`. Each has one way to write a target, for example an email address only in small English letters. Price: a
  real address that is written in another way cannot be used, and a new format is a change in the code.
- **No format for a street address.** People write the same one in many ways, and false warnings teach a person to ignore the real one. It stays free text, so the person is always asked.
- **The agent sends only the target, and never a name.** We thought about denying a known name with another target, but a stranger can change one letter of the name. The names in the question are
  the words of the person, from the mandate.
- **The authority writes the warning,** from the signed mandate and the signed request. So a dishonest broker cannot hide it.
- **No list is a no, and an empty list means "always ask".** Price: two values that look alike, so a test checks that both stay as they are in the signed text.
- **A yes is for one time.** It does not add the target to the list. A target that really changed needs a new mandate and a revoke of the old one. Price: the totals start from zero.
- **One target for each action, and one limit for the whole list.** Price: no separate limit for the landlord and for the electricity company.
- **The list is in the mandate,** so whoever holds the mandate can read it: the program of the agent, and the broker. Price: less privacy. If each company has a broker of its own, a separate
  mandate for the bank would keep the accounts from the others.
- **The bank is another program, `cmd/bank`.** Price: more lines that appear twice.
- **`mandate.5`,** because an older broker would not look at the list. Price: old mandates stop working. The approval did not change: it already holds the exact details.

## The agent does not wait for a report

The broker tells the authority what the agent tried, so that the person can see it. It did this before the answer of the agent was finished, and a slow authority held the answer for 3 seconds. An agent that
gives up earlier would think that its payment failed. Now the report goes out by itself. Price: a report that is on its way is lost if the broker stops at that moment, and
an authority that is slow has more reports open at the same time, each for up to 3 seconds. A decision never depended on a report, so nothing else changes.
