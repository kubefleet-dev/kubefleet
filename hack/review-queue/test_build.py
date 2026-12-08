"""Tests for the review queue rules.

The cases are real pull requests recorded from kubefleet-dev/kubefleet on
2026-12-08 (testdata/pulls.json). Some cases change one field of a recorded
pull request to reach a rule that no open pull request hit that day.

Run with: python3 -m unittest discover -s hack/review-queue
"""

import collections
import copy
import json
import os
import unittest

import build

HERE = os.path.dirname(os.path.abspath(__file__))

with open(os.path.join(HERE, "testdata", "pulls.json"), encoding="utf-8") as f:
    RECORDED = json.load(f)
PULLS = {pr["number"]: pr for pr in RECORDED["pulls"]}
DEFAULT_BRANCH = RECORDED["defaultBranch"]


def pull(number, **changes):
    """Returns a copy of a recorded pull request, with some fields changed."""
    pr = copy.deepcopy(PULLS[number])
    for key, value in changes.items():
        pr[key] = value
    return pr


def with_rollup(pr, state, failing=()):
    pr["commits"]["nodes"][0]["commit"]["statusCheckRollup"] = {
        "state": state,
        "contexts": {"nodes": [{"__typename": "CheckRun", "name": n, "conclusion": "FAILURE"} for n in failing]},
    }
    return pr


class DecideTest(unittest.TestCase):

    def test_recorded(self):
        cases = [
            # (pull request, kind, who, reason)
            (1088, "draft", ["britaniar"], "Draft"),
            (953, "blocked", [], "Blocked by #951"),
            (946, "blocked", [], "Blocked by #1072"),
            (897, "blocked", [], "Blocked by #894"),
            (1053, "author", ["NopeCharon"], "Has merge conflicts"),
            (1083, "author", ["britaniar"], "Failing checks: unit-and-integration-tests"),
            # markdown-link-check also fails here, but only the test failure is named.
            (888, "author", ["ytimocin"], "Failing checks: unit-and-integration-tests"),
            (1072, "author", ["ytimocin"], "2 open review thread(s) need an answer"),
            (954, "reviewer", ["sjwaight"], "New commits since changes were requested"),
            # Only markdown-link-check fails, which is advisory, so the reviewer is next.
            (930, "reviewer", ["sjwaight"], "New commits since changes were requested"),
            (867, "reviewer", ["michaelawyu", "ytimocin"], "New commits since the last review comments"),
            (900, "reviewer", ["michaelawyu"], "Review requested"),
            (894, "reviewer", [], "Needs more approvals"),
            (886, "merge", [], "Approved and green"),
            (1087, "unassigned", [], "Only the team kubefleet-maintainers is requested"),
            (385, "unassigned", [], "No reviewer requested"),
            # Says "Stacked on #823", but #823 is no longer open.
            (824, "unassigned", [], "No reviewer requested"),
        ]
        for number, kind, who, reason in cases:
            with self.subTest(pr=number):
                pr = PULLS[number]
                got = build.decide(pr, build.find_blockers(pr, RECORDED["pulls"], DEFAULT_BRANCH))
                self.assertEqual((got["kind"], got["who"], got["reason"]), (kind, who, reason),
                                 f"decide(#{number}) = {got['kind']}, {got['who']}, {got['reason']!r}, want {kind}, {who}, {reason!r}")

    def test_changed(self):
        stale = pull(954)
        stale["commits"]["nodes"][0]["commit"]["committedDate"] = "2020-01-01T00:00:00Z"
        answered = pull(1072)
        for thread in answered["reviewThreads"]["nodes"]:
            for comment in thread["latest"]["nodes"]:
                comment["author"] = {"login": "ytimocin", "__typename": "User"}
        cases = [
            # (name, pull request, kind, who, reason)
            ("approved while checks still run", with_rollup(pull(886), "PENDING"), "merge", [], "Approved, checks still running"),
            ("approved with a failing test", with_rollup(pull(886), "FAILURE", ["e2e-tests (default)"]),
             "author", ["weng271190436"], "Failing checks: e2e-tests (default)"),
            ("only advisory checks fail", with_rollup(pull(886), "FAILURE", ["codecov/patch", "markdown-link-check"]),
             "merge", [], "Approved and green"),
            ("changes requested and no commit since", stale, "author", ["aarvnd"], "Changes requested by sjwaight"),
            ("the author answered every thread", answered, "reviewer", ["michaelawyu"], "The author answered the open review thread(s)"),
            ("a draft that is also stacked", pull(953, isDraft=True), "draft", ["ytimocin"], "Draft"),
        ]
        for name, pr, kind, who, reason in cases:
            with self.subTest(name):
                got = build.decide(pr, build.find_blockers(pr, RECORDED["pulls"], DEFAULT_BRANCH))
                self.assertEqual((got["kind"], got["who"], got["reason"]), (kind, who, reason),
                                 f"decide({name}) = {got['kind']}, {got['who']}, {got['reason']!r}, want {kind}, {who}, {reason!r}")


class FindBlockersTest(unittest.TestCase):

    def test_find_blockers(self):
        open_prs = RECORDED["pulls"]
        cases = [
            # (name, pull request, want)
            ("stacked on another branch", PULLS[951], [950]),
            ("two pull requests on one base", PULLS[896], [894]),
            ("the bottom of a stack", PULLS[1072], []),
            ("names a pull request that is not open", PULLS[824], []),
            ("targets main", PULLS[1087], []),
            ("says depends on", pull(1087, body="Depends on #1072 for the API."), [1072]),
            ("names itself", pull(1087, body="Stacked on #1087"), []),
            ("mentions without a keyword", pull(1087, body="See #1072 for context."), []),
        ]
        for name, pr, want in cases:
            with self.subTest(name):
                got = build.find_blockers(pr, open_prs, DEFAULT_BRANCH)
                self.assertEqual(got, want, f"find_blockers({name}) = {got}, want {want}")

    def test_fork_branch_is_not_a_stack(self):
        fork = copy.deepcopy(PULLS[950])
        fork["isCrossRepository"] = True
        open_prs = [fork if p["number"] == 950 else p for p in RECORDED["pulls"]]
        pr = pull(951, body="")
        got = build.find_blockers(pr, open_prs, DEFAULT_BRANCH)
        self.assertEqual(got, [], f"find_blockers(base matches a fork branch) = {got}, want []")


class SplitChecksTest(unittest.TestCase):

    def test_split_checks(self):
        cases = [
            # (name, pull request, blocking, advisory)
            ("test and link check fail", PULLS[888], ["unit-and-integration-tests"], ["markdown-link-check"]),
            ("only the link check fails", PULLS[930], [], ["markdown-link-check"]),
            ("nothing fails", PULLS[886], [], []),
        ]
        for name, pr, blocking, advisory in cases:
            with self.subTest(name):
                got_blocking, got_advisory, _ = build.split_checks(pr)
                self.assertEqual((got_blocking, got_advisory), (blocking, advisory),
                                 f"split_checks({name}) = {got_blocking}, {got_advisory}, want {blocking}, {advisory}")


class SuggestTest(unittest.TestCase):

    def test_suggest(self):
        maintainers = {"alice", "bob", "carol", "dave"}
        active = {"alice", "bob", "carol"}
        cases = [
            # (name, commits, reviews, issue authors, load, want)
            ("most history first", {"alice": 5, "bob": 2}, {}, set(), {}, ["alice", "bob"]),
            ("reviews count like commits", {"alice": 1}, {"bob": 4}, set(), {}, ["bob", "alice"]),
            ("the issue author ranks high", {"alice": 3}, {}, {"carol"}, {}, ["carol", "alice"]),
            ("busy reviewers rank lower", {"alice": 3, "bob": 2}, {}, set(), {"alice": 4}, ["bob", "alice"]),
            ("inactive maintainers are left out", {"dave": 9, "alice": 1}, {}, set(), {}, ["alice"]),
            ("the author is left out", {"erin": 9, "alice": 1}, {}, set(), {}, ["alice"]),
            ("non-maintainers are left out", {"zed": 9}, {}, set(), {}, []),
        ]
        for name, commits, reviews, issue_authors, load, want in cases:
            with self.subTest(name):
                got = build.suggest("erin", maintainers | {"erin"}, active | {"erin"}, collections.Counter(commits),
                                    collections.Counter(reviews), issue_authors, collections.Counter(load))
                self.assertEqual(got, want, f"suggest({name}) = {got}, want {want}")


if __name__ == "__main__":
    unittest.main()
