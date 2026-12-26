"""An agent with no AI: it asks for a fixed list of actions.

If something goes wrong here, the problem is in the system and not in what a model decided.
"""

import sys

from broker_client import BrokerClient, connect

STEPS = [
    ("company-a", "read_claim"),
    ("company-b", "read_claim"),
    ("company-a", "cancel_policy"),
]


def run(broker: BrokerClient) -> bool:
    """Ask for every step. A refusal, or having to wait for the person, is a normal answer.

    Returns False if something failed.
    """
    ok = True
    for company, action in STEPS:
        answer = broker.act(company, action)
        print(f"{company} {action:<13} -> {answer}", flush=True)
        ok = ok and (answer.done or answer.denied or answer.waiting)
    return ok


if __name__ == "__main__":
    sys.exit(0 if run(connect()) else 1)
