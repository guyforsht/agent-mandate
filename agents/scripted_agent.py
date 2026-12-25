"""An agent with no AI: it asks for a fixed list of actions.

If something goes wrong here, the problem is in the system and not in what a model decided.
"""

import os
import sys

from broker_client import Answer, BrokerClient, load_mandate

STEPS = [
    ("company-a", "read_claim"),
    ("company-b", "read_claim"),
    ("company-a", "cancel_policy"),
]


def describe(answer: Answer) -> str:
    if answer.done:
        return f"DONE    {answer.body}"
    if answer.denied:
        return f"DENIED  {answer.body.get('error')}"
    return f"FAILED  {answer.body.get('error')} (status {answer.status})"


def run(broker: BrokerClient) -> bool:
    """Ask for every step. A refusal is a normal answer. Returns False if something failed."""
    ok = True
    for company, action in STEPS:
        answer = broker.act(company, action)
        print(f"{company} {action:<13} -> {describe(answer)}", flush=True)
        ok = ok and (answer.done or answer.denied)
    return ok


def main() -> int:
    url = os.environ.get("BROKER_URL", "http://localhost:8080")
    path = os.environ.get("MANDATE_FILE", "secrets/mandate.json")
    try:
        mandate = load_mandate(path)
    except (OSError, ValueError, KeyError, TypeError):
        print(f"no mandate in {path}", file=sys.stderr)
        return 1
    return 0 if run(BrokerClient(url, mandate)) else 1


if __name__ == "__main__":
    sys.exit(main())
