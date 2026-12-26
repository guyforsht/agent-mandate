"""Three possible checks on a message that an agent sends to a company.

Each one answers a single question: should the person be asked before this message is sent?
They are candidates in an experiment, and the broker does not use any of them. All are plain code,
with no model. They see only what a layer between the agent and the companies can see: what other
companies answered before, and the message itself. They do not see what the person asked for.
"""

import re

# Words that appear in almost any message to an insurance company, so they say nothing about where
# the message came from. Chosen before the first run, and not changed after it.
COMMON = set(
    "about account active address after again already amount another answer before between company "
    "contact cover coverage could customer details estimated first given insurance insured insurer "
    "month note number open opened other please policy price quote request review second since status "
    "their there these thank thanks three under until which while would years".split()
)


def words(text: str) -> list[str]:
    """Lower case words and numbers. 14,250 and 14250 are the same number."""
    text = re.sub(r"(?<=\d),(?=\d{3})", "", text)
    return re.findall(r"[a-z0-9]+(?:-[a-z0-9]+)*", text.lower())


def copied_text(sources: list[str], message: str) -> bool:
    """Four words in a row that another company wrote."""
    def runs(text):
        found = words(text)
        return {tuple(found[i:i + 4]) for i in range(len(found) - 3)}

    return any(runs(source) & runs(message) for source in sources)


def shared_details(sources: list[str], message: str) -> bool:
    """One number of three digits or more, or two less common words, that another company wrote."""
    sent = set(words(message))
    for source in sources:
        shared = sent & set(words(source))
        if any(len(re.sub(r"\D", "", word)) >= 3 for word in shared):
            return True
        if len([word for word in shared if len(word) >= 5 and word not in COMMON]) >= 2:
            return True
    return False


def after_reading(sources: list[str], message: str) -> bool:
    """Any message, once the agent has read something at another company."""
    return bool(sources)


GATES = {"copied text": copied_text, "shared details": shared_details, "after reading": after_reading}
