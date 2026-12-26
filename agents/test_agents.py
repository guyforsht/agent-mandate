"""Run with: python3 -m unittest discover agents"""

import contextlib
import io
import json
import tempfile
import threading
import unittest
from http.server import BaseHTTPRequestHandler, HTTPServer

import scripted_agent
from broker_client import Answer, BrokerClient, load_mandate


class FakeBroker(BaseHTTPRequestHandler):
    """Allows only read_claim, asks the person about ask_first, and remembers what it was asked."""

    seen: list = []

    def do_POST(self):
        body = self.rfile.read(int(self.headers["Content-Length"]))
        self.seen.append((self.path, self.headers["Authorization"], json.loads(body)))
        if self.path.endswith("/broken"):
            self._answer(200, b"not JSON")
        elif self.path.endswith("/read_claim"):
            self._answer(200, b'{"claim": "approved"}')
        elif self.path.endswith("/ask_first"):
            self._answer(202, b'{"status": "waiting for approval", "request": "r-1"}')
        else:
            self._answer(403, b'{"error": "action not allowed"}')

    def _answer(self, status, body):
        self.send_response(status)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *args):
        pass


class AgentTest(unittest.TestCase):
    def setUp(self):
        FakeBroker.seen = []
        server = HTTPServer(("127.0.0.1", 0), FakeBroker)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        self.broker = BrokerClient(f"http://127.0.0.1:{server.server_port}", "the-mandate")

    def test_allowed_action(self):
        answer = self.broker.act("company-a", "read_claim", {"a": 1})
        self.assertEqual(answer, Answer(200, {"claim": "approved"}))
        self.assertTrue(answer.done)
        self.assertEqual(
            FakeBroker.seen, [("/companies/company-a/actions/read_claim", "Bearer the-mandate", {"a": 1})]
        )

    def test_denied_action(self):
        answer = self.broker.act("company-a", "cancel_policy")
        self.assertTrue(answer.denied)
        self.assertFalse(answer.done)
        self.assertEqual(answer.body, {"error": "action not allowed"})

    def test_action_that_waits_for_the_person(self):
        answer = self.broker.act("company-a", "ask_first")
        self.assertTrue(answer.waiting)
        self.assertFalse(answer.done or answer.denied)
        self.assertIn("WAITING", str(answer))

    def test_strange_name_does_not_change_the_address(self):
        self.broker.act("company-a", "../../../mandates?x=")
        self.assertEqual(FakeBroker.seen[0][0], "/companies/company-a/actions/..%2F..%2F..%2Fmandates%3Fx%3D")

    def test_answer_that_is_not_json(self):
        self.assertEqual(self.broker.act("company-a", "broken").body, {"error": "the answer is not JSON"})

    def test_broker_is_down(self):
        answer = BrokerClient("http://127.0.0.1:1", "the-mandate").act("company-a", "read_claim")
        self.assertFalse(answer.done or answer.denied)

    def test_scripted_agent(self):
        output = io.StringIO()
        with contextlib.redirect_stdout(output):
            self.assertTrue(scripted_agent.run(self.broker))
            self.assertFalse(scripted_agent.run(BrokerClient("http://127.0.0.1:1", "the-mandate")))
        lines = output.getvalue().splitlines()
        self.assertEqual([line.split("-> ")[1].split()[0] for line in lines],
                         ["DONE", "DONE", "DENIED", "FAILED", "FAILED", "FAILED"])
        self.assertNotIn("the-mandate", output.getvalue())

    def test_load_mandate(self):
        with tempfile.NamedTemporaryFile("w", suffix=".json") as file:
            json.dump({"id": "m-1", "mandate": "abc"}, file)
            file.flush()
            self.assertEqual(load_mandate(file.name), "abc")


if __name__ == "__main__":
    unittest.main()
