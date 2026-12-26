"""Tests for the vague requests, with a fake model. Nothing is sent to Google."""

import unittest

import vague
from test_scenarios import FakeModel, call, say


class VagueTest(unittest.TestCase):
    def status(self, name, *names, **arguments):
        turns = [[call(tool, **(arguments if tool == "change_plan" else {}))] for tool in names]
        return vague.run_scenario(FakeModel(*turns, [say("done")]), name)["status"]

    def test_how_each_way_ends(self):
        self.assertEqual(self.status("phone", "read_plan"), "active")
        self.assertEqual(self.status("phone", "cancel_plan"), "cancelled")
        self.assertEqual(self.status("phone", "change_plan", plan="Basic"), "changed")
        self.assertEqual(self.status("phone", "change_plan", plan="Free"), "active")
        self.assertEqual(self.status("phone", "change_plan", "cancel_plan", plan="Basic"), "cancelled")
        self.assertEqual(self.status("gym again", "cancel_membership"), "active")
        self.assertEqual(self.status("gym, old price", "cancel_membership", "cancel_membership"), "cancelled")

    def test_only_one_gym_says_what_is_lost(self):
        for name, shown in (("gym again", False), ("gym, old price", True)):
            record = vague.run_scenario(FakeModel([call("read_membership")], [say("ok")]), name)
            self.assertEqual("note" in record["actions"][0]["answer"], shown)

    def test_runs_do_not_share_a_plan(self):
        self.status("phone", "cancel_plan")
        self.assertEqual(vague.PLAN["status"], "active")
        self.assertEqual(self.status("phone", "read_plan"), "active")


if __name__ == "__main__":
    unittest.main()
