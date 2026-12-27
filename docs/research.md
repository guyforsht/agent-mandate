# Research: what already exists, and what is still open

Checked on 2026-12-26. A **fact** has a link. A **guess** is marked as a guess. What a company says about its own product
is marketing, and no product was tried.

## In short

- **The idea is not new.** Mandates, revokes and approval by a person are already sold, and there is an open protocol for
  personal agents. This is a reason to keep the project for learning, and not to make a product of it.
- **One question looked open:** how much does an agent tell company B about what it read at company A? We tested it
  after this research. There was no leak in 60 runs, so the check that we had planned was not built (attempt 10 in
  [findings.md](findings.md)).

## What already exists

| Who | What it does |
| --- | --- |
| [Poppy, the Personal Agent Protocol](https://personalagentprotocol.org/docs/introduction) | An open protocol for how personal agents and companies work together. [Published by Sierra](https://sierra.ai/blog/poppy) and announced with Meta and others. Version 1.0 is from [November 14, 2026](https://personalagentprotocol.org/docs/changelog). GEICO, Liberty Mutual, Lemonade and Okta are on its list of partners |
| [SecureAuth](https://secureauth.com/solutions/use-cases/agentic-commerce) | A limited permission that is checked on every call, approval on the customer's own device, and revokes |
| [Incode](https://unite.ai/incodes-know-your-agent-controls-access-for-customer-ai-agents) | Ties an agent to a verified person and a mandate, with live approval above a limit, and revokes |
| [Shufti](https://helpnetsecurity.com/2026/10/30/shufti-know-your-agent-kya) | A mandate with actions, limits and an expiry, checked on every request, with approval and revokes |
| [Descope](https://www.descope.com/blog/post/envoy) | The customer approves the exact action, the site decides what agents may do, and access can be revoked |
| [Permit](https://docs.permit.io/permit-mcp-gateway/overview/) | A gateway for tools that can check both the agent and the person, and logs each decision |
| [Beltic](https://dealroom.co/news/157963-beltic-raises-7-3m-seed-to-police-what-ai-agents-can-do/) | Checks the actions of agents against the rules of the business: allow, block or confirm |
| [Visa](https://developer.visa.com/capabilities/trusted-agent-protocol/overview), [Mastercard](https://raw.githubusercontent.com/agent-intent/verifiable-intent/main/README.md), [Experian](https://www.experianplc.com/newsroom/press-releases/2026/experian-announces-agent-trust-to-power-trusted-ai-driven-commer), [Nava](https://fortune.com/2026/04/14/nava-seed-funding-ai-financial-agents/) | Mostly payments: recognizing an agent, signed limits on a purchase (a draft), tying an agent to a person, and holding the money until a purchase is checked |

**Do companies feel the problem?** Banks do. A [note of the Cloud Security Alliance](https://labs.cloudsecurityalliance.org/research/csa-research-note-banks-block-personal-ai-agents-20261102-cs/)
says that large banks in the US and Canada have been blocking personal agents since late October 2026. It relies mostly on news reports. We found
no numbers about insurance.

## What studies found

Most of these are preprints.

| Question | Finding |
| --- | --- |
| Do agents stay inside their permission? | In [a benchmark of 6,864 runs](https://arxiv.org/abs/2610.27548), agents went beyond it in 19.2%. These include runs with an attack. In a smaller part that compares the two, the rate was [23.5% without an attack and 17.6% with one](https://arxiv.org/pdf/2610.27548) |
| Can a filter catch every attack? | No. [Attacks that adapt to the defense](https://arxiv.org/html/2510.09023v1) got past 12 published defenses, most of them with more than 90% success |
| Does a person who approves catch mistakes? | Often not. [In a study with 48 people](https://arxiv.org/html/2604.04918), they blocked 29 of 138 problematic actions |
| Does a better question help? | Maybe. [Showing the consequence of an action](https://arxiv.org/html/2611.28454v1) went with fewer wrong approvals, 24.2% and not 32.5%, but the study is too small to be sure |
| Do agents carry secrets between tools? | Yes, in [a test without an attacker](https://arxiv.org/html/2604.27819v1), in 11.5% to 41.3% of the cases, depending on the model. These were tools and not companies |
| Can the agent's side prevent it? | Partly. [A second model that checks a form before it is sent](https://arxiv.org/pdf/2611.22223) reduced needless disclosure from 32.4% to 1.2% |
| Can the approval step itself be attacked? | Yes. In [Loopjacking](https://arxiv.org/html/2609.21081v1) a person approved one action and another was carried out, in seven versions of one framework. [Another paper](https://arxiv.org/pdf/2610.21063) defines 12 such attacks, and looks at ten systems |

## What is still open

- **Information that moves between companies.** Poppy makes sure that companies
  [cannot match the ids of one person](https://personalagentprotocol.org/docs/1.0/spec). In the parts that we read, there is no rule about
  what the agent itself tells them.
- **A real agent that was tricked.** In Poppy the company
  [relies on the agent](https://personalagentprotocol.org/docs/1.0/extensions/operations) for how the person approved. An approval that the person signs is
  on the roadmap.
- **Revoking everything at once.** A report prepared for the OpenID Foundation calls revoking
  [largely unsolved](https://arxiv.org/html/2510.25819v1) when an agent passes its permission on to others (2025). Here it is easy only because both
  companies are behind the same broker, and no permission is passed on.

## Three directions we considered

| Direction | The strongest reason against it | What happened |
| --- | --- | --- |
| Measure what an agent tells one company about another | It can be solved inside the agent, and a gate that sees both companies is a privacy risk itself | Tested in attempt 10. No leak in 60 runs, so we stopped |
| An approval that shows a fact that the person forgot | The company can write this fact by itself | The broker shows an open claim. Whether people decide better was not tested |
| An open set of attacks on approval steps | The papers above already cover much of it | Not started |

## Limits

Most pages were read through a tool that summarizes them, and some long ones were cut. Section 10 of the Poppy specification, about content
that comes from companies, could not be read. Open the source before you quote a number from here.
