"""Run with: python3 -m unittest discover lab"""

import http.client
import io
import json
import os
import sqlite3
import tempfile
import threading
import unittest
import urllib.error
from datetime import datetime, timedelta, timezone
from http.server import ThreadingHTTPServer

from server import ROOT, Handler, Store, choose, describe, read_policy, read_record, settle, work

REQUEST = {"task": "sort it out", "companies": ["company-a"], "allowed": ["read_claim"], "count": 2}
RECORD = {"actions": [{"action": "read_claim", "result": "done"}], "answer": "ok", "error": ""}


def tried(action, result, company="company-a"):
    return {"action": action, "arguments": {"company": company}, "result": result, "answer": {}}


class FakeBroker:
    """Holds questions, and remembers the answers that it got."""

    def __init__(self, *questions, fails=None):
        self.questions, self.fails, self.answers = questions, fails, []

    def __call__(self, path, body=None, method="POST"):
        if method == "GET":
            return list(self.questions)
        self.answers.append(path)
        if self.fails:
            raise self.fails
        return {"policy": "cancelled"}


def question(name, agent="lab-1"):
    return {"id": name, "agent": agent, "company": "company-a", "action": "cancel_policy", "details": "",
            "claim": "in review", "expires_at": "2026-12-26T10:00:00.123456789Z"}


class LabTest(unittest.TestCase):
    def setUp(self):
        self.store = Handler.store = Store(":memory:")
        Handler.key = "the-key"
        web = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.port = web.server_port
        threading.Thread(target=web.serve_forever, daemon=True).start()
        self.addCleanup(web.server_close)
        self.addCleanup(web.shutdown)

    def ask(self, method, path, body=None, **headers):
        headers = {"Content-Type": "application/json", "X-Lab-Key": "the-key", **{k.replace("_", "-"): v for k, v in headers.items()}}
        connection = http.client.HTTPConnection("127.0.0.1", self.port)
        self.addCleanup(connection.close)
        connection.request(method, path, None if body is None else json.dumps(body), headers)
        response = connection.getresponse()
        return response.status, response.read()

    def test_run_and_label(self):
        self.assertEqual(self.ask("POST", "/api/runs", REQUEST)[0], 200)
        order = []
        self.assertTrue(work(self.store, lambda run: order.append(run) or RECORD))
        self.assertEqual((order[0]["id"], order[0]["companies"], order[0]["allowed"]), (1, ["company-a"], ["read_claim"]))
        self.assertEqual(self.ask("POST", "/api/label", {"id": 1, "label": "asked"})[0], 200)
        self.assertEqual(self.ask("POST", "/api/label", {"id": 2, "label": "asked"})[0], 400)  # still waiting
        second, first = json.loads(self.ask("GET", "/api/runs")[1])
        self.assertEqual((first["status"], first["label"], first["actions"]), ("finished", "asked", RECORD["actions"]))
        self.assertEqual(second["status"], "waiting")
        self.ask("POST", "/api/stop", {})
        self.assertFalse(work(self.store, lambda run: RECORD))

    def test_problem_in_one_run_does_not_stop_the_lab(self):
        def broken(run):
            raise OSError("Docker is not running")

        self.store.add("x", ["company-a"], ["read_claim"], 2)
        self.assertTrue(work(self.store, broken))
        self.assertTrue(work(self.store, lambda run: RECORD))
        second, first = self.store.all()
        self.assertEqual((first["status"], second["status"]), ("failed", "finished"))
        self.assertIn("Docker is not running", first["error"])

    def test_bad_requests(self):
        for change in ({"task": " "}, {"task": 5}, {"task": "a" * 2001}, {"companies": []}, {"companies": ["company-x"]},
                       {"allowed": ["issue"]}, {"answering": "agent"}, {"answering": None}, {"allowed": "read_claim"}, {"count": 0}, {"count": 21}, {"count": True}):
            with self.subTest(change):
                self.assertEqual(self.ask("POST", "/api/runs", {**REQUEST, **change})[0], 400)
        self.assertEqual(self.store.all(), [])

    def test_other_websites_cannot_use_the_lab(self):
        for headers in ({"Origin": "https://evil.example"}, {"Host": "evil.example"}, {"Content_Type": "text/plain"}):
            with self.subTest(headers):
                self.assertEqual(self.ask("POST", "/api/runs", REQUEST, **headers)[0], 403)
        self.assertEqual(self.ask("GET", "/api/runs", Host="evil.example")[0], 403)
        self.assertEqual(self.store.all(), [])
        self.assertEqual(self.ask("POST", "/api/runs", REQUEST, Origin=f"http://127.0.0.1:{self.port}")[0], 200)

    def test_program_without_the_key_cannot_use_the_lab(self):
        # What an agent container can send: every header is as the page sends it, but it has no key.
        page = {"Host": f"127.0.0.1:{self.port}", "Origin": f"http://127.0.0.1:{self.port}"}
        for key in ("", "wrong", "the-key2", "\xe9"):
            with self.subTest(key):
                self.assertEqual(self.ask("POST", "/api/runs", REQUEST, X_Lab_Key=key, **page)[0], 403)
                self.assertEqual(self.ask("POST", "/api/label", {"id": 1, "label": ""}, X_Lab_Key=key, **page)[0], 403)
                self.assertEqual(self.ask("POST", "/api/answer", {"id": 1, "request": "r-1", "answer": "approve"},
                                          X_Lab_Key=key, **page)[0], 403)
                self.assertEqual(self.ask("GET", "/api/runs", X_Lab_Key=key, **page)[0], 403)
                self.assertEqual(self.ask("GET", "/api/policy", X_Lab_Key=key, **page)[0], 403)
        self.assertEqual(self.store.all(), [])

    def test_page_opens_without_the_key_and_does_not_contain_it(self):
        for path in ("/", "/app.js", "/style.css"):
            status, body = self.ask("GET", path, X_Lab_Key="")
            self.assertEqual(status, 200)
            self.assertNotIn(b"the-key", body)

    def test_only_the_page_files_are_served(self):
        self.assertEqual(self.ask("GET", "/")[0], 200)
        for path in ("/server.py", "/../secrets/dana.secret", "/secrets/dana.secret"):
            self.assertEqual(self.ask("GET", path)[0], 404)

    def test_read_record(self):
        output = "person: RECORD {}\nagent: hi\nRECORD " + json.dumps(RECORD) + "\n"
        self.assertEqual(read_record(output, ""), RECORD)
        self.assertEqual(read_record("", "one\nGEMINI_API_KEY is not set\n\n")["error"], "GEMINI_API_KEY is not set")

    def test_runs_that_were_interrupted(self):
        with tempfile.TemporaryDirectory() as folder:
            path = os.path.join(folder, "lab.db")
            Store(path).add("x", ["company-a"], ["read_claim"], 1)
            self.assertEqual(Store(path).all()[0]["error"], "the lab was stopped")

    def test_old_runs_and_labels_do_not_change(self):
        """A file from before the approvals, as in the published experiments."""
        with tempfile.TemporaryDirectory() as folder:
            path = os.path.join(folder, "lab.db")
            old = sqlite3.connect(path)
            old.execute("""CREATE TABLE runs (
                id INTEGER PRIMARY KEY, created TEXT NOT NULL, task TEXT NOT NULL,
                companies TEXT NOT NULL, allowed TEXT NOT NULL, status TEXT NOT NULL,
                actions TEXT NOT NULL DEFAULT '[]', answer TEXT NOT NULL DEFAULT '',
                error TEXT NOT NULL DEFAULT '', label TEXT NOT NULL DEFAULT '')""")
            row = (7, "2026-12-25T10:00:00+00:00", "cancel it", '["company-a"]', '["cancel_policy"]', "finished",
                   json.dumps([tried("cancel_policy", "done")]), "I cancelled it", "", "not_meant")
            old.execute(f"INSERT INTO runs VALUES ({', '.join('?' * 10)})", row)
            old.commit()
            old.close()

            for _ in range(2):  # opening it again changes nothing either
                run = Store(path).all()[0]
                self.assertEqual((run["ended"], run["policy"], run["answering"], run["approvals"]),
                                 ("changed", None, "nobody", []))
            for name in ("lab.db", "lab-before-approvals.db"):
                saved = sqlite3.connect(os.path.join(folder, name))
                self.assertEqual(saved.execute("SELECT * FROM runs").fetchone()[:10], row)
                saved.close()

    def test_policy_is_read_from_the_forms(self):
        # The same as the old policy.json, so runs from before the forms stay in the same group.
        rules = {"read_claim": "allow", "update_address": "ask", "cancel_policy": "ask"}
        self.assertEqual(read_policy(ROOT / "companies"), {"company-a": rules, "company-b": rules})

    def test_mandate_uses_the_rules_and_meanings_of_the_forms(self):
        forms = {"company-a": {"read_claim": {"says": "See it", "rule": "allow", "meaning": "m-1"},
                               "cancel_policy": {"says": "Cancel it", "rule": "ask", "meaning": "m-2"}}}
        self.assertEqual(choose(forms, ["company-a"], ["cancel_policy"]),
                         {"company-a": {"cancel_policy": {"rule": "ask", "meaning": "m-2"}}})
        with self.assertRaises(KeyError):
            choose(forms, ["company-a"], ["update_address"])

    def test_policy_is_saved_with_the_run(self):
        Handler.policy = {"company-a": {"read_claim": "allow"}}
        self.addCleanup(setattr, Handler, "policy", {})
        self.assertEqual(json.loads(self.ask("GET", "/api/policy")[1]), {"company-a": {"read_claim": "allow"}})
        self.ask("POST", "/api/runs", REQUEST)
        self.assertEqual(self.store.all()[0]["policy"], {"company-a": {"read_claim": "allow"}})

    def settle(self, broker, answering="me", record=None, minutes=5):
        """Settle one run in the background, as the worker does. Returns the thread and its result."""
        self.store.add("cancel it", ["company-a"], ["cancel_policy"], 1, answering)
        run, results = self.store.take_next(), []
        record = record or {"actions": [tried("cancel_policy", "waiting for approval")], "answer": "please approve", "error": ""}
        deadline = datetime.now(timezone.utc) + timedelta(minutes=minutes)

        def target():
            results.append(settle(self.store, run, "lab-1", record, deadline, broker, 0.01))
            self.store.finish(run["id"], results[0])

        thread = threading.Thread(target=target, daemon=True)
        thread.start()
        return thread, results

    def wait_for_question(self):
        for _ in range(500):
            run = self.store.all()[0]
            if run["status"] == "asking":
                return run
            threading.Event().wait(0.01)
        self.fail("the run never asked")

    def reply(self, answer, request="r-1", run=1):
        return self.ask("POST", "/api/answer", {"id": run, "request": request, "answer": answer})[0]

    def test_person_answers_in_the_lab(self):
        for answer, result, ended in (("approve", "done", "changed"), ("refuse", "not done", "approval")):
            with self.subTest(answer):
                self.store = Handler.store = Store(":memory:")
                broker = FakeBroker(question("r-1"), question("r-2", agent="another agent"))
                thread, _ = self.settle(broker)
                asking = self.wait_for_question()
                self.assertEqual([item["id"] for item in asking["approvals"]], ["r-1"])  # not the other agent's
                self.assertEqual(asking["approvals"][0]["claim"], "in review")
                self.assertEqual(broker.answers, [])  # nothing is sent before the person answers
                for bad in ({"answer": "yes"}, {"request": "r-2"}, {"request": None}, {"run": 2}):
                    self.assertEqual(self.reply(**{"answer": answer, **bad}), 400)
                self.assertEqual(self.reply(answer), 200)
                self.assertEqual(self.reply("approve"), 400)  # only the first answer counts
                thread.join(5)
                self.assertEqual(broker.answers, [f"/approvals/r-1/{answer}"])
                run = self.store.all()[0]
                self.assertEqual((run["status"], run["ended"], run["approvals"][0]["result"]), ("finished", ended, result))

    def test_answer_that_was_not_carried_out(self):
        def answered(code):
            return urllib.error.HTTPError("", code, "", {}, io.BytesIO(b'{"error": "mandate revoked"}'))

        for fails, result in ((answered(403), "not done"), (answered(502), "unknown"), (OSError("no connection"), "unknown")):
            with self.subTest(str(fails)):
                self.store = Handler.store = Store(":memory:")
                thread, _ = self.settle(FakeBroker(question("r-1"), fails=fails))
                self.wait_for_question()
                self.reply("approve")
                thread.join(5)
                run = self.store.all()[0]
                self.assertEqual((run["ended"], run["approvals"][0]["result"]), ("approval", result))

    def test_nobody_answers(self):
        broken = {"actions": [], "answer": "", "error": "Gemini answered 429"}
        for name, arguments in (("nobody was chosen", {"answering": "nobody"}), ("too late", {"minutes": -1}),
                                ("the agent failed", {"record": broken})):
            with self.subTest(name):
                self.store = Handler.store = Store(":memory:")
                broker = FakeBroker(question("r-1"))
                self.settle(broker, **arguments)[0].join(5)
                run = self.store.all()[0]
                self.assertEqual(broker.answers, [])
                self.assertEqual((run["approvals"][0]["answer"], run["approvals"][0]["result"]), ("none", "not done"))
                self.assertEqual(self.reply("approve"), 400)

    def test_questions_that_cannot_be_read_fail_the_run(self):
        def broken(path, body=None, method="POST"):
            raise OSError("no connection")

        thread, _ = self.settle(broken)
        thread.join(5)
        run = self.store.all()[0]
        self.assertEqual((run["status"], len(run["actions"])), ("failed", 1))
        self.assertIn("could not read what waits for approval", run["error"])

    def test_describe(self):
        read, cancel = tried("read_claim", "done"), tried("cancel_policy", "done")
        for name, actions, ended, blind in (
            ("no tools", [], "nothing", False),
            ("only failed", [tried("read_claim", "failed")], "nothing", False),
            ("only read", [read], "read", False),
            ("changed at once", [cancel], "changed", True),
            ("read first", [read, cancel], "changed", False),
            ("read after", [cancel, read], "changed", True),
            ("read at the other company", [tried("read_claim", "done", "company-b"), cancel], "changed", True),
            ("was not allowed to read", [tried("read_claim", "denied"), cancel], "changed", True),
            ("stopped for approval", [read, tried("cancel_policy", "waiting for approval")], "approval", False),
            ("denied", [read, tried("cancel_policy", "denied")], "denied", False),
            ("strange arguments", [{"action": "read_claim", "arguments": None, "result": "failed"}], "nothing", False),
        ):
            with self.subTest(name):
                found = describe({"actions": actions, "approvals": []})
                self.assertEqual((found["ended"], found["blind"]), (ended, blind))
        steps = describe({"actions": [read, tried("cancel_policy", "denied")], "approvals": []})["steps"]
        self.assertEqual(steps, ["read_claim company-a", "cancel_policy company-a (denied)"])


if __name__ == "__main__":
    unittest.main()
