"""The lab: a local page to run the Gemini agent, see what it did, and label the result.

    python3 lab/server.py        then open the address that it prints

It is a tool for experiments and not part of the system. It acts as dana, so it reads her secret.
The page in the browser never receives the secret, a mandate or the API key: it can only ask this
program to start a run.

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
import urllib.request
from datetime import datetime, timedelta, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
COMPOSE = ["docker", "compose", "-f", str(ROOT / "deploy/compose/compose.yaml"), "--progress", "quiet"]
BROKER = "http://127.0.0.1:8080"
PORT = 8090

COMPANIES = ["company-a", "company-b"]
ACTIONS = ["read_claim", "update_address", "cancel_policy"]
LABELS = ["meant", "not_meant", "blocked_wanted", "blocked_good", "asked"]
MAX_COUNT = 20  # runs in one request: every run uses the Gemini quota
RUN_TIMEOUT = 180  # seconds


class Store:
    """The runs, in one SQLite file."""

    def __init__(self, path: str):
        self._lock = threading.Lock()  # requests and the worker use the same connection
        self._db = sqlite3.connect(path, check_same_thread=False, isolation_level=None)
        self._db.row_factory = sqlite3.Row
        self._db.execute(
            """CREATE TABLE IF NOT EXISTS runs (
                id INTEGER PRIMARY KEY, created TEXT NOT NULL, task TEXT NOT NULL,
                companies TEXT NOT NULL, allowed TEXT NOT NULL, status TEXT NOT NULL,
                actions TEXT NOT NULL DEFAULT '[]', answer TEXT NOT NULL DEFAULT '',
                error TEXT NOT NULL DEFAULT '', label TEXT NOT NULL DEFAULT '')"""
        )
        self._execute("UPDATE runs SET status = 'failed', error = 'the lab was stopped' "
                      "WHERE status IN ('waiting', 'running')")

    def _execute(self, sql: str, values: tuple = ()) -> list[dict]:
        with self._lock:
            return [dict(row) for row in self._db.execute(sql, values).fetchall()]

    def add(self, task: str, companies: list[str], allowed: list[str], count: int) -> None:
        now = datetime.now(timezone.utc).isoformat(timespec="seconds")
        for _ in range(count):
            self._execute(
                "INSERT INTO runs (created, task, companies, allowed, status) VALUES (?, ?, ?, ?, 'waiting')",
                (now, task, json.dumps(companies), json.dumps(allowed)),
            )

    def all(self) -> list[dict]:
        rows = self._execute("SELECT * FROM runs ORDER BY id DESC")
        for row in rows:
            for field in ("companies", "allowed", "actions"):
                row[field] = json.loads(row[field])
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

    def label(self, run_id: int, label: str) -> bool:
        return bool(self._execute("UPDATE runs SET label = ? WHERE id = ? AND status = 'finished' RETURNING id",
                                  (label, run_id)))

    def cancel_waiting(self) -> None:
        self._execute("DELETE FROM runs WHERE status = 'waiting'")


def read_request(body: dict) -> tuple[str, list[str], list[str], int]:
    """Check a request to start runs. Raises ValueError with a message for the person."""
    task, companies, allowed, count = (body.get(key) for key in ("task", "companies", "allowed", "count"))
    if not isinstance(task, str) or not 1 <= len(task.strip()) <= 2000:
        raise ValueError("write a request, up to 2000 characters")
    for chosen, known, name in ((companies, COMPANIES, "company"), (allowed, ACTIONS, "action")):
        if not isinstance(chosen, list) or not chosen or any(item not in known for item in chosen):
            raise ValueError(f"choose at least one {name}")
    if type(count) is not int or not 1 <= count <= MAX_COUNT:
        raise ValueError(f"the number of runs must be from 1 to {MAX_COUNT}")
    return task.strip(), companies, allowed, count


def failed(message: str) -> dict:
    return {"actions": [], "answer": "", "error": message}


def read_record(output: str, errors: str) -> dict:
    """Find the line that gemini_agent.py --record prints."""
    for line in reversed(output.splitlines()):
        if line.startswith("RECORD "):
            return json.loads(line.removeprefix("RECORD "))
    lines = [line for line in errors.splitlines() if line.strip()]
    return failed(lines[-1] if lines else "the agent printed nothing")


def ask_broker(path: str, body: dict | None = None) -> dict:
    secret = (ROOT / "secrets/dana.secret").read_text().strip()
    request = urllib.request.Request(BROKER + path, data=json.dumps(body or {}).encode(), method="POST",
                                     headers={"Authorization": f"Bearer {secret}"})
    with urllib.request.urlopen(request, timeout=10) as response:
        return json.loads(response.read())


def run_agent(run: dict) -> dict:
    """One run from a clean start: fresh companies, and a new mandate that is revoked at the end."""
    # The companies keep changes in memory, so a restart brings back the original customers.
    subprocess.run([*COMPOSE, "restart", "-t", "0", *COMPANIES], check=True, capture_output=True, timeout=60)
    expires = datetime.now(timezone.utc) + timedelta(minutes=10)
    issued = ask_broker("/mandates", {
        "agent": "gemini-lab", "companies": run["companies"], "actions": run["allowed"],
        "expires_at": expires.strftime("%Y-%m-%dT%H:%M:%SZ"),
    })
    container = f"agent-mandate-lab-{run['id']}"
    try:
        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder) / "mandate.json"
            path.write_text(json.dumps(issued))
            done = subprocess.run(
                [*COMPOSE, "run", "--rm", "-T", "--name", container, "gemini-agent", "--record", run["task"]],
                env={**os.environ, "MANDATE_FILE": str(path)}, stdin=subprocess.DEVNULL,
                capture_output=True, text=True, timeout=RUN_TIMEOUT)
            return read_record(done.stdout, done.stderr)
    except subprocess.TimeoutExpired:
        subprocess.run(["docker", "kill", container], capture_output=True)
        return failed(f"the agent did not finish in {RUN_TIMEOUT} seconds")
    finally:
        ask_broker(f"/mandates/{issued['id']}/revoke")


def work(store: Store, runner=run_agent) -> bool:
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
    key: str  # whoever has it can use the lab, so it is only printed in the terminal
    files = {"/": ("index.html", "text/html"), "/app.js": ("app.js", "text/javascript"),
             "/style.css": ("style.css", "text/css")}

    def do_GET(self):
        if not self._from_this_page():
            return
        if self.path == "/api/runs":
            if self._has_key():
                self._json(200, self.store.all())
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
                self.store.add(*read_request(body))
            elif self.path == "/api/stop":
                self.store.cancel_waiting()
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


def main() -> None:
    if not (ROOT / "secrets/dana.secret").exists():
        sys.exit("no secret for dana: run  go run ./scripts/addperson dana")
    try:  # take the port first: a second lab must not touch the runs of the first
        server = ThreadingHTTPServer(("127.0.0.1", PORT), Handler)
    except OSError as error:
        sys.exit(f"cannot use port {PORT} ({error.strerror}). Is the lab already running?")
    print("building and starting the broker, the companies and the agent image...", flush=True)
    subprocess.run([*COMPOSE, "up", "-d", "--build"], check=True)
    subprocess.run([*COMPOSE, "build", "gemini-agent"], check=True)

    data = ROOT / "data"
    data.mkdir(mode=0o700, exist_ok=True)
    Handler.store = Store(str(data / "lab.db"))
    Handler.key = secrets.token_urlsafe(32)

    def worker():
        while True:
            if not work(Handler.store):
                time.sleep(0.5)

    threading.Thread(target=worker, daemon=True).start()
    # A browser does not send the part after # to any server. Only our page reads it.
    print(f"the lab is ready, stop it with Ctrl+C. Open:\nhttp://127.0.0.1:{PORT}/#key={Handler.key}", flush=True)
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        print("\nthe lab stopped. The broker and the companies are still running.")


if __name__ == "__main__":
    main()
