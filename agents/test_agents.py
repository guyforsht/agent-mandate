"""Run with: python3 -m unittest discover agents"""

import contextlib
import io
import json
import tempfile
import threading
import unittest
from http.server import BaseHTTPRequestHandler, HTTPServer

import scripted_agent
from broker_client import Answer, BrokerClient, load_mandate, signer


class FakeBroker(BaseHTTPRequestHandler):
    """Allows only read_claim, asks the person about ask_first, and remembers what it was asked."""

    seen: list = []
    proofs: list = []

    def do_POST(self):
        body = self.rfile.read(int(self.headers["Content-Length"]))
        self.proofs.append(self.headers["Agent-Proof"])
        self.seen.append((self.path, self.headers["Authorization"], json.loads(body)))
        if self.path.endswith("/broken"):
            self._answer(200, b"not JSON")
        elif self.path.endswith("/read_claim"):
            self._answer(200, b'{"claim": "approved"}')
        elif "/company-says/" in self.path:
            self._answer(int(self.path.rsplit("/", 1)[1]), b"{}", company=True)
        elif self.path.endswith("/ask_first"):
            self._answer(202, b'{"status": "waiting for approval", "request": "r-1"}')
        else:
            self._answer(403, b'{"error": "action not allowed"}')

    def _answer(self, status, body, company=False):
        self.send_response(status)
        if company:
            self.send_header("Answered-By", "company")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *args):
        pass


def fake_sign(method, path, body):
    return f"signed {method} {path} {body.decode()}"


class AgentTest(unittest.TestCase):
    def setUp(self):
        FakeBroker.seen, FakeBroker.proofs = [], []
        server = HTTPServer(("127.0.0.1", 0), FakeBroker)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        self.url = f"http://127.0.0.1:{server.server_port}"
        self.broker = BrokerClient(self.url, "the-mandate", fake_sign)

    def test_allowed_action(self):
        answer = self.broker.act("company-a", "read_claim", {"a": 1})
        self.assertEqual(answer, Answer(200, {"claim": "approved"}))
        self.assertTrue(answer.done)
        self.assertEqual(
            FakeBroker.seen, [("/companies/company-a/actions/read_claim", "Bearer the-mandate", {"a": 1})]
        )
        # Exactly what was sent, byte for byte. Otherwise the broker refuses it.
        self.assertEqual(FakeBroker.proofs, ['signed POST /companies/company-a/actions/read_claim {"a": 1}'])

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

    def test_status_of_the_company_is_not_one_of_the_broker(self):
        for status, done in ((200, True), (202, True), (403, False)):
            answer = self.broker.act("company-says", str(status))
            self.assertEqual((answer.done, answer.waiting, answer.denied), (done, False, False), status)

    def test_strange_name_does_not_change_the_address(self):
        self.broker.act("company-a", "../../../mandates?x=")
        self.assertEqual(FakeBroker.seen[0][0], "/companies/company-a/actions/..%2F..%2F..%2Fmandates%3Fx%3D")

    def test_answer_that_is_not_json(self):
        self.assertEqual(self.broker.act("company-a", "broken").body, {"error": "the answer is not JSON"})

    def test_broker_is_down(self):
        answer = BrokerClient("http://127.0.0.1:1", "the-mandate", fake_sign).act("company-a", "read_claim")
        self.assertFalse(answer.done or answer.denied)

    def test_scripted_agent(self):
        output = io.StringIO()
        with contextlib.redirect_stdout(output):
            self.assertTrue(scripted_agent.run(self.broker))
            self.assertFalse(scripted_agent.run(BrokerClient("http://127.0.0.1:1", "the-mandate", fake_sign)))
        lines = output.getvalue().splitlines()
        self.assertEqual([line.split("-> ")[1].split()[0] for line in lines],
                         ["DONE", "DONE", "DENIED", "FAILED", "FAILED", "FAILED"])
        self.assertNotIn("the-mandate", output.getvalue())

    def test_request_that_cannot_be_signed_is_not_sent(self):
        for program in ("/no/such/program", "false"):
            sign = signer(program, "agent.key", "mandate.json")
            answer = BrokerClient(self.url, "the-mandate", sign).act("company-a", "read_claim")
            self.assertEqual(answer, Answer(0, {"error": "cannot sign the request"}))
        self.assertEqual(FakeBroker.seen, [])

    def test_signer(self):
        # "echo" prints its arguments, so we see what agentsign would get.
        sign = signer("echo", "agent.key", "mandate.json")
        self.assertEqual(sign("POST", "/x", b"{}"), "agent.key mandate.json POST /x")

    def test_load_mandate(self):
        with tempfile.NamedTemporaryFile("w", suffix=".json") as file:
            json.dump({"id": "m-1", "mandate": "abc"}, file)
            file.flush()
            self.assertEqual(load_mandate(file.name), "abc")


if __name__ == "__main__":
    unittest.main()
