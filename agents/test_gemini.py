"""Tests for the Gemini agent with a fake model. Nothing is sent to Google.

Run with: python3 -m unittest discover agents
"""

import contextlib
import io
import json
import threading
import unittest
import unittest.mock
from http.server import BaseHTTPRequestHandler, HTTPServer

import gemini_agent
from broker_client import Answer, BrokerClient
from gemini_agent import GeminiModel, ModelError
from test_agents import FakeBroker, fake_sign


def call(name, **arguments):
    return {"type": "function_call", "id": f"call-{name}", "name": name, "arguments": arguments}


def say(text):
    return {"type": "model_output", "content": [{"type": "text", "text": text}]}


class FakeModel:
    """Answers with a prepared list of turns, and remembers what it was shown."""

    def __init__(self, *turns):
        self.turns = list(turns)
        self.shown = []

    def next_steps(self, history):
        self.shown.append(json.loads(json.dumps(history)))
        return self.turns.pop(0)


def serve(test, handler):
    server = HTTPServer(("127.0.0.1", 0), handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    test.addCleanup(server.server_close)
    test.addCleanup(server.shutdown)
    return f"http://127.0.0.1:{server.server_port}"


class RunTest(unittest.TestCase):
    def setUp(self):
        FakeBroker.seen = []
        self.broker = BrokerClient(serve(self, FakeBroker), "the-mandate", fake_sign)
        self.output = io.StringIO()

    def run_agent(self, model):
        with contextlib.redirect_stdout(self.output):
            return gemini_agent.run(model, self.broker, "sort out my insurance")

    def test_model_decides_and_broker_answers(self):
        thought = {"type": "thought", "signature": "abc"}
        model = FakeModel(
            [thought, call("read_claim", company="company-a"), call("cancel_policy", company="company-b")],
            [call("update_address", company="company-a", address="5 New Street")],
            [say("I read the claim. "), say("The rest was denied.")],
        )

        self.assertEqual(self.run_agent(model), "I read the claim. The rest was denied.")
        self.assertEqual(
            [(path, details) for path, _, details in FakeBroker.seen],
            [
                ("/companies/company-a/actions/read_claim", {}),
                ("/companies/company-b/actions/cancel_policy", {}),
                ("/companies/company-a/actions/update_address", {"address": "5 New Street"}),
            ],
        )
        # The second time, the model sees its own steps unchanged and the two results.
        second = model.shown[1]
        self.assertEqual(second[1], thought)
        results = [(step["call_id"], json.loads(step["result"][0]["text"])) for step in second[4:]]
        self.assertEqual(results, [
            ("call-read_claim", {"result": "done", "answer": {"claim": "approved"}}),
            ("call-cancel_policy", {"result": "denied", "answer": {"error": "action not allowed"}}),
        ])

    def test_model_never_sees_the_mandate(self):
        model = FakeModel([call("read_claim", company="company-a")], [say("done")])
        self.run_agent(model)
        self.assertEqual(FakeBroker.seen[0][1], "Bearer the-mandate")  # the broker got it
        self.assertNotIn("the-mandate", json.dumps(model.shown) + self.output.getvalue())

    def test_actions_are_known_even_after_an_error(self):
        class BreaksAfterOneTurn(FakeModel):
            def next_steps(self, history):
                if not self.turns:
                    raise ModelError("too many requests")
                return super().next_steps(history)

        actions = []
        with self.assertRaises(ModelError), contextlib.redirect_stdout(self.output):
            gemini_agent.run(BreaksAfterOneTurn([call("cancel_policy", company="company-a")]), self.broker, "x", actions)
        self.assertEqual(actions, [{
            "action": "cancel_policy", "arguments": {"company": "company-a"},
            "result": "denied", "answer": {"error": "action not allowed"},
        }])

    def test_unknown_tool_does_not_reach_the_broker(self):
        model = FakeModel([call("issue_mandate", company="company-a")], [say("ok")])
        self.run_agent(model)
        self.assertEqual(FakeBroker.seen, [])
        self.assertIn("no such tool", json.dumps(model.shown[1]))

    def test_model_is_told_that_the_person_must_approve(self):
        waiting = Answer(202, {"status": "waiting for approval", "request": "r-1"})
        model = FakeModel([call("cancel_policy", company="company-a")], [say("Please approve it.")])
        with unittest.mock.patch.object(self.broker, "act", return_value=waiting) as act:
            self.run_agent(model)
        act.assert_called_once()
        result = json.loads(model.shown[1][-1]["result"][0]["text"])
        self.assertEqual(result["result"], "waiting for approval")
        self.assertIn("not done", result["answer"]["note"])

    def test_strange_arguments(self):
        model = FakeModel([{**call("read_claim"), "arguments": None}, call("read_claim", company=7)], [say("ok")])
        self.assertEqual(self.run_agent(model), "ok")

    def test_model_that_never_stops(self):
        turns = [[call("read_claim", company="company-a")]] * (gemini_agent.MAX_TURNS + 5)
        with self.assertRaises(ModelError):
            self.run_agent(FakeModel(*turns))
        self.assertEqual(len(FakeBroker.seen), gemini_agent.MAX_TURNS)


class FakeGemini(BaseHTTPRequestHandler):
    status, answer, seen = 200, {}, []

    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        self.seen.append((self.path, self.headers["x-goog-api-key"], body))
        data = json.dumps(self.answer).encode()
        self.send_response(self.status)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, *args):
        pass


class GeminiModelTest(unittest.TestCase):
    def ask(self, status, answer):
        FakeGemini.status, FakeGemini.answer, FakeGemini.seen = status, answer, []
        return GeminiModel("the-key", "some-model", serve(self, FakeGemini)).next_steps([{"type": "user_input"}])

    def test_request_and_answer(self):
        self.assertEqual(self.ask(200, {"status": "requires_action", "steps": [say("hi")]}), [say("hi")])
        path, key, body = FakeGemini.seen[0]
        self.assertEqual((path, key), ("/interactions", "the-key"))
        self.assertEqual((body["model"], body["store"], body["input"]), ("some-model", False, [{"type": "user_input"}]))
        self.assertEqual([tool["name"] for tool in body["tools"]], ["read_claim", "update_address", "cancel_policy"])

    def test_problems_become_model_errors(self):
        for status, answer, expected in [
            (429, {"error": {"message": "too many requests"}}, "429: too many requests"),
            (500, ["strange"], "500: no details"),
            (200, {"status": "incomplete", "steps": [say("half")]}, "status incomplete"),
        ]:
            with self.subTest(expected), self.assertRaises(ModelError) as caught:
                self.ask(status, answer)
            self.assertIn(expected, str(caught.exception))
            self.assertNotIn("the-key", str(caught.exception))


if __name__ == "__main__":
    unittest.main()
