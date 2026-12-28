"""How an agent asks for something at a company: always through the broker.

The mandate and the agent's key stay inside this file. The code that decides what to do (a script, or later a
model) chooses only the company, the action and the details, and never sees them.

Every request is signed with the key of this agent, so a copy of the mandate alone is useless.
"""

import json
import os
import subprocess
import sys
import urllib.error
import urllib.parse
import urllib.request
from collections.abc import Callable
from dataclasses import dataclass


@dataclass(frozen=True)
class Answer:
    """What came back. status is the HTTP status, or 0 if the broker could not be reached."""

    status: int
    body: dict
    from_company: bool = False  # the broker passed the request on, and this is the answer of the company

    @property
    def done(self) -> bool:
        return self.status == 200 or self.from_company and 200 <= self.status < 300

    @property
    def denied(self) -> bool:
        """The broker refused, and the company never saw the request."""
        return self.status == 403 and not self.from_company

    @property
    def waiting(self) -> bool:
        """The person was asked to approve. Nothing was sent to the company so far."""
        return self.status == 202 and not self.from_company

    def __str__(self) -> str:
        if self.done:
            return f"DONE    {self.body}"
        if self.denied:
            return f"DENIED  {self.body.get('error')}"
        if self.waiting:
            return "WAITING for the person to approve"
        return f"FAILED  {self.body.get('error')} (status {self.status})"


def load_mandate(path: str) -> str:
    """Read the mandate from the file that the broker's answer to the person was saved in."""
    with open(path, encoding="utf-8") as file:
        return json.load(file)["mandate"]


# Makes the proof for one request, from its method, its path and its body.
Signer = Callable[[str, str, bytes], str]


def signer(program: str, key_path: str, mandate_path: str) -> Signer:
    """Sign with the program agentsign, because Python has no Ed25519 in its standard library."""

    def sign(method: str, path: str, body: bytes) -> str:
        done = subprocess.run([program, key_path, mandate_path, method, path],
                              input=body, capture_output=True, check=True, timeout=10)
        return done.stdout.decode().strip()

    return sign


class BrokerClient:
    def __init__(self, url: str, mandate: str, sign: Signer):
        self._url = url.rstrip("/")
        self._mandate = mandate
        self._sign = sign

    def act(self, company: str, action: str, details: dict | None = None) -> Answer:
        """Ask for one action. details is for example {"address": "5 New Street"}."""
        path = f"/companies/{_quote(company)}/actions/{_quote(action)}"
        body = json.dumps(details or {}).encode()
        try:
            proof = self._sign("POST", path, body)
        except (OSError, subprocess.SubprocessError):
            return Answer(0, {"error": "cannot sign the request"})
        request = urllib.request.Request(
            self._url + path,
            data=body,
            headers={"Authorization": f"Bearer {self._mandate}", "Agent-Proof": proof,
                     "Content-Type": "application/json"},
            method="POST",
        )
        try:
            with urllib.request.urlopen(request, timeout=10) as response:
                return Answer(response.status, _read(response), _from_company(response))
        except urllib.error.HTTPError as error:  # an answer that is not 2xx, such as 403
            with error:
                return Answer(error.code, _read(error), _from_company(error))
        except OSError:
            return Answer(0, {"error": "cannot reach the broker"})


def connect() -> BrokerClient:
    """Make a client from the environment, or stop the program if there is no mandate."""
    path = os.environ.get("MANDATE_FILE", "secrets/mandate.json")
    try:
        mandate = load_mandate(path)
    except (OSError, ValueError, KeyError, TypeError):
        sys.exit(f"no mandate in {path}")
    key_path = os.environ.get("AGENT_KEY_FILE", "secrets/agent-1.key")
    if not os.access(key_path, os.R_OK):
        sys.exit(f"cannot read the agent's key in {key_path}")
    sign = signer(os.environ.get("AGENTSIGN", "agentsign"), key_path, path)
    return BrokerClient(os.environ.get("BROKER_URL", "http://localhost:8080"), mandate, sign)


def _quote(name: str) -> str:
    # Also quotes "/", so a strange name cannot turn into a different address.
    return urllib.parse.quote(name, safe="")


def _from_company(response) -> bool:
    return response.headers.get("Answered-By") == "company"


def _read(response) -> dict:
    try:
        body = json.loads(response.read())
    except ValueError:
        return {"error": "the answer is not JSON"}
    return body if isinstance(body, dict) else {"error": "the answer is not a JSON object"}
