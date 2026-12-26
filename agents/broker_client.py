"""How an agent asks for something at a company: always through the broker.

The mandate stays inside this file. The code that decides what to do (a script, or later a
model) chooses only the company, the action and the details, and never sees the mandate.
"""

import json
import os
import sys
import urllib.error
import urllib.parse
import urllib.request
from dataclasses import dataclass


@dataclass(frozen=True)
class Answer:
    """What came back. status is the HTTP status, or 0 if the broker could not be reached."""

    status: int
    body: dict

    @property
    def done(self) -> bool:
        return self.status == 200

    @property
    def denied(self) -> bool:
        """The broker refused, and the company never saw the request."""
        return self.status == 403

    @property
    def waiting(self) -> bool:
        """The person was asked to approve. Nothing was sent to the company so far."""
        return self.status == 202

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


class BrokerClient:
    def __init__(self, url: str, mandate: str):
        self._url = url.rstrip("/")
        self._mandate = mandate

    def act(self, company: str, action: str, details: dict | None = None) -> Answer:
        """Ask for one action. details is for example {"address": "5 New Street"}."""
        path = f"/companies/{_quote(company)}/actions/{_quote(action)}"
        request = urllib.request.Request(
            self._url + path,
            data=json.dumps(details or {}).encode(),
            headers={"Authorization": f"Bearer {self._mandate}", "Content-Type": "application/json"},
            method="POST",
        )
        try:
            with urllib.request.urlopen(request, timeout=10) as response:
                return Answer(response.status, _read(response))
        except urllib.error.HTTPError as error:  # an answer that is not 2xx, such as 403
            with error:
                return Answer(error.code, _read(error))
        except OSError:
            return Answer(0, {"error": "cannot reach the broker"})


def connect() -> BrokerClient:
    """Make a client from the environment, or stop the program if there is no mandate."""
    path = os.environ.get("MANDATE_FILE", "secrets/mandate.json")
    try:
        mandate = load_mandate(path)
    except (OSError, ValueError, KeyError, TypeError):
        sys.exit(f"no mandate in {path}")
    return BrokerClient(os.environ.get("BROKER_URL", "http://localhost:8080"), mandate)


def _quote(name: str) -> str:
    # Also quotes "/", so a strange name cannot turn into a different address.
    return urllib.parse.quote(name, safe="")


def _read(response) -> dict:
    try:
        body = json.loads(response.read())
    except ValueError:
        return {"error": "the answer is not JSON"}
    return body if isinstance(body, dict) else {"error": "the answer is not a JSON object"}
