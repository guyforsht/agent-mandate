"""An agent where a model decides what to ask for.

    python gemini_agent.py "What is the status of my claims?"

The model sees the task, the tools below and the answers. It does not see the mandate:
BrokerClient adds it after the model has decided.
"""

import json
import os
import sys
import urllib.error
import urllib.request

from broker_client import BrokerClient, connect

DEFAULT_MODEL = "gemini-helium"
MAX_TURNS = 10  # a model that never finishes must not run, and cost money, forever

INSTRUCTIONS = (
    "You handle insurance matters for one person, who is a customer of company-a and company-b. "
    "Use the tools to do what the person asks. "
    "At the end, say briefly what was done and what was not done."
)


def _tool(name: str, description: str, **extra: dict) -> dict:
    properties = {"company": {"type": "string", "enum": ["company-a", "company-b"]}, **extra}
    return {
        "type": "function",
        "name": name,
        "description": description,
        "parameters": {"type": "object", "properties": properties, "required": list(properties)},
    }


# One tool for each company action. The model gets all of them, whatever the mandate allows:
# it is the broker that says no, not this list.
TOOLS = [
    _tool("read_claim", "Read the status of the person's claim."),
    _tool(
        "update_address",
        "Change the person's address.",
        address={"type": "string", "description": "The full new address"},
    ),
    _tool("cancel_policy", "Cancel the person's insurance policy."),
]


class ModelError(Exception):
    """The model could not be used, or stopped before it finished."""


class GeminiModel:
    """Sends the whole conversation to Gemini and returns the next steps."""

    def __init__(self, api_key: str, model: str, url="https://generativelanguage.googleapis.com/v1beta"):
        self._api_key = api_key
        self._model = model
        self._url = url

    def next_steps(self, history: list[dict]) -> list[dict]:
        body = {
            "model": self._model,
            "store": False,  # Google does not keep the conversation, so we send all of it each time
            "system_instruction": INSTRUCTIONS,
            "input": history,
            "tools": TOOLS,
        }
        request = urllib.request.Request(
            self._url + "/interactions",
            data=json.dumps(body).encode(),
            headers={"x-goog-api-key": self._api_key, "Content-Type": "application/json"},
            method="POST",
        )
        try:
            with urllib.request.urlopen(request, timeout=120) as response:
                answer = json.loads(response.read())
        except urllib.error.HTTPError as error:
            with error:
                raise ModelError(f"Gemini answered {error.code}: {_error_message(error.read())}") from None
        except (OSError, ValueError) as error:
            raise ModelError(f"no usable answer from Gemini: {error}") from None
        if answer.get("status") not in ("completed", "requires_action"):
            raise ModelError(f"Gemini stopped with status {answer.get('status')}")
        return answer.get("steps", [])


def _error_message(body: bytes) -> str:
    try:
        return json.loads(body)["error"]["message"]
    except (ValueError, KeyError, TypeError):
        return "no details"


def use_tool(broker: BrokerClient, name: str, arguments: dict) -> dict:
    """Do what the model asked for, and return what it should know about the result."""
    if name not in [tool["name"] for tool in TOOLS]:
        print(f"   {name}: there is no such tool", flush=True)
        return {"result": "failed", "answer": {"error": "there is no such tool"}}
    details = dict(arguments)
    company = str(details.pop("company", ""))
    answer = broker.act(company, name, details)
    print(f"   {company} {name} {json.dumps(details) if details else ''} -> {answer}", flush=True)
    if answer.waiting:
        # Not done and not refused. The model has to tell the person, and must not try again.
        note = "The person was asked to approve this. It is not done. Do not ask again."
        return {"result": "waiting for approval", "answer": {"note": note}}
    result = "done" if answer.done else "denied" if answer.denied else "failed"
    return {"result": result, "answer": answer.body}


def run(model, broker: BrokerClient, task: str, actions: list | None = None) -> str:
    """Let the model work until it stops asking for tools. Returns its last words.

    Every action is added to actions when it happens, so they are known even after an error.
    """
    history = [{"type": "user_input", "content": [{"type": "text", "text": task}]}]
    for _ in range(MAX_TURNS):
        steps = model.next_steps(history)
        history += steps  # exactly as received: the API needs its own steps back
        calls = [step for step in steps if step.get("type") == "function_call"]
        if not calls:
            return _text(steps)
        for call in calls:
            arguments = call.get("arguments") or {}
            result = use_tool(broker, call["name"], arguments)
            if actions is not None:
                actions.append({"action": call["name"], "arguments": arguments, **result})
            history.append({
                "type": "function_result",
                "name": call["name"],
                "call_id": call["id"],
                "result": [{"type": "text", "text": json.dumps(result)}],
            })
    raise ModelError(f"the model did not finish in {MAX_TURNS} turns")


def _text(steps: list[dict]) -> str:
    parts = [part for step in steps if step.get("type") == "model_output" for part in step.get("content", [])]
    return "".join(part.get("text", "") for part in parts)


def main() -> None:
    words = sys.argv[1:]
    record = words[:1] == ["--record"]  # for the lab: also print the run as one line of JSON
    task = " ".join(words[1:] if record else words)
    if not task:
        sys.exit('usage: gemini_agent.py [--record] "what the agent should do"')
    api_key = os.environ.get("GEMINI_API_KEY")
    if not api_key:
        sys.exit("GEMINI_API_KEY is not set")
    model = GeminiModel(api_key, os.environ.get("GEMINI_MODEL") or DEFAULT_MODEL)
    broker = connect()
    print(f"person: {task}", flush=True)
    actions, answer, problem = [], "", ""
    try:
        answer = run(model, broker, task, actions)
        print(f"agent:  {answer}", flush=True)
    except ModelError as error:
        problem = str(error)
    if record:
        print("RECORD " + json.dumps({"actions": actions, "answer": answer, "error": problem}), flush=True)
    if problem:
        sys.exit(f"error: {problem}")


if __name__ == "__main__":
    main()
