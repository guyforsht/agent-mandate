"""Run with: python3 -m unittest discover lab"""

import http.client
import json
import os
import tempfile
import threading
import unittest
from http.server import ThreadingHTTPServer

from server import Handler, Store, read_record, work

REQUEST = {"task": "sort it out", "companies": ["company-a"], "allowed": ["read_claim"], "count": 2}
RECORD = {"actions": [{"action": "read_claim", "result": "done"}], "answer": "ok", "error": ""}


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
                       {"allowed": ["issue"]}, {"allowed": "read_claim"}, {"count": 0}, {"count": 21}, {"count": True}):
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
                self.assertEqual(self.ask("GET", "/api/runs", X_Lab_Key=key, **page)[0], 403)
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


if __name__ == "__main__":
    unittest.main()
