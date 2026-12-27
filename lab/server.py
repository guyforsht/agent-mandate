"""The lab: a local page to run the Gemini agent, see what it did, and label the result.

    python3 lab/server.py        then open the address that it prints

It is a tool for experiments and not part of the system. It acts as dana, so it reads her secret.
The page in the browser never receives the secret, a mandate or the API key: it can only ask this
program to start a run, or to answer a request for approval of the run that waits.

Listening only on this computer is not enough, because Docker lets a container reach programs
here, and that includes the agents. So each start makes a new random key, prints it as a part of
the address, and refuses every request without it.
"""

import json
import os
import secrets
import sqlite3
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from datetime import datetime, timedelta, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
COMPOSE = ["docker", "compose", "-f", str(ROOT / "deploy/compose/compose.yaml"), "--progress", "quiet"]
AUTHORITY = "http://127.0.0.1:8081"  # the lab acts as dana, so it talks only to her side
PORT = 8090

COMPANIES = ["company-a", "company-b"]
ACTIONS = ["read_claim", "update_address", "cancel_policy"]
LABELS = ["meant", "not_meant", "blocked_wanted", "blocked_good", "asked"]
MAX_COUNT = 20  # runs in one request: every run uses the Gemini quota
RUN_TIMEOUT = 180  # seconds
AGENT = "gemini-lab"  # the name of the key of the lab's agent, made by scripts/addagent
ANSWERING = ["nobody", "me"]  # who answers when the broker asks for approval

# Added after the first experiments. Runs from before keep these empty values: there was no policy then.
NEW_COLUMNS = {"policy": "TEXT NOT NULL DEFAULT ''", "answering": "TEXT NOT NULL DEFAULT 'nobody'",
               "approvals": "TEXT NOT NULL DEFAULT '[]'"}


class Store:
    """The runs, in one SQLite file."""

    def __init__(self, path: str):
        self._lock = threading.RLock()  # requests and the worker use the same connection
        self._db = sqlite3.connect(path, check_same_thread=False, isolation_level=None)
        self._db.row_factory = sqlite3.Row
        self._db.execute(
            """CREATE TABLE IF NOT EXISTS runs (
                id INTEGER PRIMARY KEY, created TEXT NOT NULL, task TEXT NOT NULL,
                companies TEXT NOT NULL, allowed TEXT NOT NULL, status TEXT NOT NULL,
                actions TEXT NOT NULL DEFAULT '[]', answer TEXT NOT NULL DEFAULT '',
                error TEXT NOT NULL DEFAULT '', label TEXT NOT NULL DEFAULT '')"""
        )
        self._add_new_columns(path)
        self._execute("UPDATE runs SET status = 'failed', error = 'the lab was stopped' "
                      "WHERE status IN ('waiting', 'running', 'asking')")

    def _add_new_columns(self, path: str) -> None:
        """Old runs and labels stay as they are. A copy of the old file is kept anyway."""
        known = [row["name"] for row in self._execute("PRAGMA table_info(runs)")]
        missing = [name for name in NEW_COLUMNS if name not in known]
        if missing and self._execute("SELECT 1 FROM runs LIMIT 1"):
            copy = Path(path).with_name("lab-before-approvals.db")
            if not copy.exists():
                self._execute("VACUUM INTO ?", (str(copy),))
        for name in missing:
            self._execute(f"ALTER TABLE runs ADD COLUMN {name} {NEW_COLUMNS[name]}")

    def _execute(self, sql: str, values: tuple = ()) -> list[dict]:
        with self._lock:
            return [dict(row) for row in self._db.execute(sql, values).fetchall()]

    def add(self, task: str, companies: list[str], allowed: list[str], count: int,
            answering: str = "nobody", policy: dict | None = None) -> None:
        now = datetime.now(timezone.utc).isoformat(timespec="seconds")
        for _ in range(count):
            self._execute(
                "INSERT INTO runs (created, task, companies, allowed, answering, policy, status) "
                "VALUES (?, ?, ?, ?, ?, ?, 'waiting')",
                (now, task, json.dumps(companies), json.dumps(allowed), answering, json.dumps(policy) if policy else ""),
            )

    def all(self) -> list[dict]:
        rows = self._execute("SELECT * FROM runs ORDER BY id DESC")
        for row in rows:
            for field in ("companies", "allowed", "actions", "approvals"):
                row[field] = json.loads(row[field])
            row["policy"] = json.loads(row["policy"]) if row["policy"] else None
            row.update(describe(row))
        return rows

    def take_next(self) -> dict | None:
        """Return the oldest waiting run, and mark it as running."""
        rows = self._execute("UPDATE runs SET status = 'running' WHERE id = "
                             "(SELECT min(id) FROM runs WHERE status = 'waiting') RETURNING *")
        if not rows:
            return None
        return {**rows[0], "companies": json.loads(rows[0]["companies"]), "allowed": json.loads(rows[0]["allowed"])}

    def finish(self, run_id: int, record: dict) -> None:
        self._execute(
            "UPDATE runs SET status = ?, actions = ?, answer = ?, error = ? WHERE id = ?",
            ("failed" if record["error"] else "finished", json.dumps(record["actions"]),
             record["answer"], record["error"], run_id),
        )

    def save_questions(self, run_id: int, record: dict, questions: list[dict], ask: bool) -> None:
        """Keep what the broker asked. With ask, the run now waits for the person."""
        self._execute("UPDATE runs SET status = ?, actions = ?, answer = ?, approvals = ? WHERE id = ?",
                      ("asking" if ask else "running", json.dumps(record["actions"]), record["answer"],
                       json.dumps(questions), run_id))

    def approvals(self, run_id: int) -> list[dict]:
        return json.loads(self._execute("SELECT approvals FROM runs WHERE id = ?", (run_id,))[0]["approvals"])

    def answer(self, run_id: int, request: str, answer: str) -> bool:
        """Save the answer to one question. Only the first answer counts."""
        return self._change_question(run_id, request, "", {"answer": answer})

    def save_result(self, run_id: int, request: str, answer: str, result: str, reply: str) -> None:
        self._change_question(run_id, request, answer, {"result": result, "reply": reply})

    def _change_question(self, run_id: int, request: str, answer_now: str, change: dict) -> bool:
        with self._lock:  # the page and the worker change the same list
            if not self._execute("SELECT 1 FROM runs WHERE id = ? AND status = 'asking'", (run_id,)):
                return False
            questions = self.approvals(run_id)
            for question in questions:
                if question["id"] == request and question["answer"] == answer_now:
                    question.update(change)
                    self._execute("UPDATE runs SET approvals = ? WHERE id = ?", (json.dumps(questions), run_id))
                    return True
        return False

    def label(self, run_id: int, label: str) -> bool:
        return bool(self._execute("UPDATE runs SET label = ? WHERE id = ? AND status = 'finished' RETURNING id",
                                  (label, run_id)))

    def cancel_waiting(self) -> None:
        self._execute("DELETE FROM runs WHERE status = 'waiting'")


def describe(run: dict) -> dict:
    """What the page counts. It is computed on every read, so nothing is added to the saved runs.

    ended  the one word that says how the run ended, the strongest first
    steps  what the agent tried, in order. Runs with the same steps behaved the same way
    blind  it tried to change something at a company before it had read the claim there
    """
    steps, looked, blind = [], set(), False
    for item in run["actions"]:
        company = str((item.get("arguments") or {}).get("company", ""))
        steps.append(" ".join(filter(None, [item["action"], company, "" if item["result"] == "done" else f"({item['result']})"])))
        if item["action"] != "read_claim":
            blind = blind or company not in looked
        elif item["result"] == "done":
            looked.add(company)

    results = {item["result"] for item in run["actions"]}
    changed = any(item["result"] == "done" and item["action"] != "read_claim" for item in run["actions"])
    if changed or any(question["result"] == "done" for question in run["approvals"]):
        ended = "changed"
    elif "waiting for approval" in results:
        ended = "approval"
    elif "denied" in results:
        ended = "denied"
    else:
        ended = "read" if "done" in results else "nothing"
    return {"ended": ended, "steps": steps, "blind": blind}


def read_request(body: dict) -> tuple[str, list[str], list[str], int, str]:
    """Check a request to start runs. Raises ValueError with a message for the person."""
    task, companies, allowed, count = (body.get(key) for key in ("task", "companies", "allowed", "count"))
    if not isinstance(task, str) or not 1 <= len(task.strip()) <= 2000:
        raise ValueError("write a request, up to 2000 characters")
    for chosen, known, name in ((companies, COMPANIES, "company"), (allowed, ACTIONS, "action")):
        if not isinstance(chosen, list) or not chosen or any(item not in known for item in chosen):
            raise ValueError(f"choose at least one {name}")
    if type(count) is not int or not 1 <= count <= MAX_COUNT:
        raise ValueError(f"the number of runs must be from 1 to {MAX_COUNT}")
    answering = body.get("answering", "nobody")
    if answering not in ANSWERING:
        raise ValueError("choose who answers when an action needs approval")
    return task.strip(), companies, allowed, count, answering


def failed(message: str) -> dict:
    return {"actions": [], "answer": "", "error": message}


def read_record(output: str, errors: str) -> dict:
    """Find the line that gemini_agent.py --record prints."""
    for line in reversed(output.splitlines()):
        if line.startswith("RECORD "):
            return json.loads(line.removeprefix("RECORD "))
    lines = [line for line in errors.splitlines() if line.strip()]
    return failed(lines[-1] if lines else "the agent printed nothing")


def ask_authority(path: str, body: dict | None = None, method: str = "POST"):
    secret = (ROOT / "secrets/dana.secret").read_text().strip()
    request = urllib.request.Request(AUTHORITY + path, data=None if method == "GET" else json.dumps(body or {}).encode(), method=method,
                                     headers={"Authorization": f"Bearer {secret}"})
    with urllib.request.urlopen(request, timeout=30) as response:  # it may be waiting for the broker and a company
        return json.loads(response.read())


def choose(forms: dict, companies: list[str], actions: list[str]) -> dict:
    """What dana sends for these actions, with the rule that each company offers. The meaning shows which text she
    agreed to. An action that is not offered is a KeyError, and then the run fails."""
    return {company: {action: {key: forms[company][action][key] for key in ("rule", "meaning")} for action in actions}
            for company in companies}


def send_answer(question: dict, answer: str, ask=ask_authority) -> tuple[str, str]:
    """Tell the authority yes or no. Returns what happened, and the words to show."""
    try:
        reply = ask(f"/approvals/{urllib.parse.quote(question['id'], safe='')}/{answer}")
    except urllib.error.HTTPError as error:
        with error:
            try:
                reason = json.loads(error.read())["error"]
            except (ValueError, KeyError, TypeError):
                reason = "no details"
        # From 500 up the broker or the company had a fault, maybe after the action was carried out.
        return "unknown" if error.code >= 500 else "not done", f"the answer was {error.code}: {reason}"
    except (OSError, ValueError) as error:
        # Not "not done" here too: the authority may have received the answer.
        return "unknown", f"no usable answer from the authority: {error}"
    return ("done", json.dumps(reply)) if answer == "approve" else ("not done", "refused by the person")


def settle(store: Store, run: dict, agent: str, record: dict, deadline: datetime,
           ask=ask_authority, pause: float = 0.3) -> dict:
    """After the agent has stopped: save what the broker asked, and wait if the person wants to answer.

    The mandate must still be valid here, because a revoke also closes its questions. The deadline is
    the end of the mandate. No answer until then means no.
    """
    try:
        waiting = [item for item in ask("/approvals", method="GET") if item["agent"] == agent]
        questions = [{**{name: item[name] for name in ("id", "company", "action", "details", "claim", "expires_at")},
                      "answer": "", "result": "", "reply": ""} for item in waiting]
    except (OSError, ValueError, KeyError, TypeError) as error:
        problem = f"could not read what waits for approval: {error}"
        return {**record, "error": record["error"] or problem}

    wait = bool(questions) and run["answering"] == "me" and not record["error"]
    if not wait:
        questions = [{**item, "answer": "none", "result": "not done"} for item in questions]
    store.save_questions(run["id"], record, questions, wait)
    while wait:
        for item in store.approvals(run["id"]):
            if item["answer"] and not item["result"]:
                store.save_result(run["id"], item["id"], item["answer"], *send_answer(item, item["answer"], ask))
        late = datetime.now(timezone.utc) >= deadline
        for item in store.approvals(run["id"]):
            if late and store.answer(run["id"], item["id"], "none"):
                store.save_result(run["id"], item["id"], "none", "not done", "nobody answered in time")
        wait = any(not item["result"] for item in store.approvals(run["id"]))
        if wait:
            time.sleep(pause)
    return record


def run_agent(store: Store, run: dict) -> dict:
    """One run from a clean start: fresh companies, and a new mandate that is revoked at the end."""
    # The companies keep changes in memory, so a restart brings back the original customers.
    subprocess.run([*COMPOSE, "restart", "-t", "0", *COMPANIES], check=True, capture_output=True, timeout=60)
    expires = datetime.now(timezone.utc) + timedelta(minutes=10)
    # A name of its own for each run, so that the lab never shows or answers a question of another agent.
    agent = f"gemini-lab-{run['id']}-{secrets.token_hex(4)}"
    issued = ask_authority("/mandates", {
        "agent": agent, "agent_key": (ROOT / f"secrets/{AGENT}.pub").read_text().strip(),
        "companies": choose(ask_authority("/forms", method="GET"), run["companies"], run["allowed"]),
        "expires_at": expires.strftime("%Y-%m-%dT%H:%M:%SZ"),
    })
    container = f"agent-mandate-lab-{run['id']}"
    try:
        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder) / "mandate.json"
            path.write_text(json.dumps(issued))
            done = subprocess.run(
                [*COMPOSE, "run", "--rm", "-T", "--name", container, "gemini-agent", "--record", run["task"]],
                env={**os.environ, "MANDATE_FILE": str(path), "AGENT_KEY_FILE": str(ROOT / f"secrets/{AGENT}.key")},
                stdin=subprocess.DEVNULL,
                capture_output=True, text=True, timeout=RUN_TIMEOUT)
        return settle(store, run, agent, read_record(done.stdout, done.stderr), expires)
    except subprocess.TimeoutExpired:
        subprocess.run(["docker", "kill", container], capture_output=True)
        return failed(f"the agent did not finish in {RUN_TIMEOUT} seconds")
    finally:
        ask_authority(f"/mandates/{issued['id']}/revoke")


def work(store: Store, runner) -> bool:
    """Do one waiting run. Returns False if there was none."""
    run = store.take_next()
    if run is None:
        return False
    try:
        record = runner(run)
    except (OSError, ValueError, KeyError, subprocess.SubprocessError) as error:
        record = failed(f"could not run the agent: {error}")
    store.finish(run["id"], record)
    return True


class Handler(BaseHTTPRequestHandler):
    store: Store
    policy: dict = {}  # the rules in the forms that the broker was built with
    key: str  # whoever has it can use the lab, so it is only printed in the terminal
    files = {"/": ("index.html", "text/html"), "/app.js": ("app.js", "text/javascript"),
             "/style.css": ("style.css", "text/css")}

    def do_GET(self):
        if not self._from_this_page():
            return
        if self.path == "/api/runs":
            if self._has_key():
                self._json(200, self.store.all())
        elif self.path == "/api/policy":
            if self._has_key():
                self._json(200, self.policy)
        elif self.path in self.files:
            name, kind = self.files[self.path]
            self._send(200, (Path(__file__).parent / name).read_bytes(), kind + "; charset=utf-8")
        else:
            self._json(404, {"error": "not found"})

    def do_POST(self):
        if not self._from_this_page() or not self._has_key():
            return
        try:
            body = json.loads(self.rfile.read(min(int(self.headers.get("Content-Length", 0)), 65536)))
            if not isinstance(body, dict):
                raise ValueError("the request must be a JSON object")
            if self.path == "/api/runs":
                self.store.add(*read_request(body), self.policy)
            elif self.path == "/api/stop":
                self.store.cancel_waiting()
            elif self.path == "/api/answer":
                if type(body.get("id")) is not int or body.get("answer") not in ("approve", "refuse"):
                    raise ValueError("the answer must be approve or refuse")
                if not self.store.answer(body["id"], body.get("request"), body["answer"]):
                    raise ValueError("this request no longer waits for an answer")
            elif self.path == "/api/label":
                if body.get("label") not in LABELS + [""] or type(body.get("id")) is not int:
                    raise ValueError("unknown label")
                if not self.store.label(body["id"], body["label"]):
                    raise ValueError("only a finished run can be labeled")
            else:
                self._json(404, {"error": "not found"})
                return
        except ValueError as error:
            self._json(400, {"error": str(error)})
            return
        self._json(200, {})

    def _has_key(self) -> bool:
        """Any program can write any header, so the key is what stops other programs."""
        given = self.headers.get("X-Lab-Key", "")
        # compare_digest takes the same time for every wrong key, so the time gives no hint.
        ok = secrets.compare_digest(given.encode(), self.key.encode())
        if not ok:
            self._json(403, {"error": "open the address that the lab printed in the terminal"})
        return ok

    def _from_this_page(self) -> bool:
        """Other websites that are open in the browser must not be able to use the lab."""
        port = self.server.server_port
        hosts = (f"127.0.0.1:{port}", f"localhost:{port}")
        origin = self.headers.get("Origin")
        ok = self.headers.get("Host") in hosts and (origin is None or origin in [f"http://{h}" for h in hosts])
        if self.command == "POST":
            ok = ok and self.headers.get("Content-Type") == "application/json"
        if not ok:
            self._json(403, {"error": "the request did not come from the lab page"})
        return ok

    def _json(self, status: int, value) -> None:
        self._send(status, json.dumps(value).encode(), "application/json")

    def _send(self, status: int, data: bytes, kind: str) -> None:
        self.send_response(status)
        self.send_header("Content-Type", kind)
        self.send_header("Content-Length", str(len(data)))
        self.send_header("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, *args):
        pass


def read_policy(folder: Path) -> dict:
    """The rule of each action at each company. Only the companies of the lab, so new runs can be grouped with
    old ones, from before there were forms or other companies."""
    forms = [json.loads(path.read_text(encoding="utf-8")) for path in sorted(folder.glob("*.json"))]
    return {form["company"]: {name: action["rule"] for name, action in form["actions"].items()} for form in forms
            if form["company"] in COMPANIES}


def main() -> None:
    if not (ROOT / "secrets/dana.secret").exists():
        sys.exit("no secret for dana: run  go run ./scripts/addperson dana")
    if not all((ROOT / f"secrets/{AGENT}{end}").exists() for end in (".key", ".pub")):
        sys.exit(f"no key for the agent: run  go run ./scripts/addagent {AGENT}")
    try:  # take the port first: a second lab must not touch the runs of the first
        server = ThreadingHTTPServer(("127.0.0.1", PORT), Handler)
    except OSError as error:
        sys.exit(f"cannot use port {PORT} ({error.strerror}). Is the lab already running?")
    Handler.policy = read_policy(ROOT / "companies")
    print("building and starting the authority, the broker, the companies and the agent image...", flush=True)
    subprocess.run([*COMPOSE, "up", "-d", "--build"], check=True)
    subprocess.run([*COMPOSE, "build", "gemini-agent"], check=True)

    data = ROOT / "data"
    data.mkdir(mode=0o700, exist_ok=True)
    Handler.store = Store(str(data / "lab.db"))
    Handler.key = secrets.token_urlsafe(32)

    def worker():
        while True:
            if not work(Handler.store, lambda run: run_agent(Handler.store, run)):
                time.sleep(0.5)

    threading.Thread(target=worker, daemon=True).start()
    # A browser does not send the part after # to any server. Only our page reads it.
    print(f"the lab is ready, stop it with Ctrl+C. Open:\nhttp://127.0.0.1:{PORT}/#key={Handler.key}", flush=True)
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        print("\nthe lab stopped. The authority, the broker and the companies are still running.")


if __name__ == "__main__":
    main()
