"""Tests for the review queue rules.

The cases are real pull requests recorded from kubefleet-dev/kubefleet on
2026-12-08 (testdata/pulls.json). The other cases change a few fields of a
recorded pull request to reach a rule that no open pull request hit that day.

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
OPEN = RECORDED["pulls"]
MAIN = RECORDED["defaultBranch"]


def pull(recorded, **changes):
    """Returns a copy of a recorded pull request, with some top-level fields changed."""
    pr = copy.deepcopy(PULLS[recorded])
    pr.update(changes)
    return pr


def actor(login, kind="User"):
    return {"login": login, "__typename": kind}


def committed(pr, at):
    pr["commits"]["nodes"][0]["commit"]["committedDate"] = at
    return pr


def checks(pr, state, runs=(), statuses=()):
    """Replaces the check results: runs are (name, conclusion), statuses are (context, state)."""
    nodes = [{"__typename": "CheckRun", "name": n, "conclusion": c} for n, c in runs]
    nodes += [{"__typename": "StatusContext", "context": n, "state": s} for n, s in statuses]
    pr["commits"]["nodes"][0]["commit"]["statusCheckRollup"] = {"state": state, "contexts": {"nodes": nodes}}
    return pr


def reviews(pr, latest=None, opinions=None):
    """Replaces the reviews. Each review is (author, state, submittedAt); author None is a deleted user."""
    def nodes(items):
        return {"nodes": [{"author": actor(l) if l else None, "state": s, "submittedAt": t} for l, s, t in items]}
    if latest is not None:
        pr["latestReviews"] = nodes(latest)
    if opinions is not None:
        pr["latestOpinionatedReviews"] = nodes(opinions)
    return pr


def thread(opener, last, at, resolved=False, outdated=False):
    return {"isResolved": resolved, "isOutdated": outdated,
            "opener": {"nodes": [{"author": opener}]},
            "latest": {"nodes": [{"createdAt": at, "author": last}]}}


def threads(pr, *items):
    pr["reviewThreads"] = {"nodes": list(items)}
    return pr


def asked(pr, login, at):
    pr["timelineItems"]["nodes"].append({"__typename": "ReviewRequestedEvent", "createdAt": at, "requestedReviewer": actor(login)})
    return pr


def requests(pr, *who):
    pr["reviewRequests"] = {"nodes": [{"requestedReviewer": w} for w in who]}
    return pr


class DecideTest(unittest.TestCase):

    def check(self, name, pr, want):
        got = build.decide(pr, build.find_blockers(pr, OPEN, MAIN))
        got = (got["kind"], got["who"], got["reason"], got["since"])
        self.assertEqual(got, want, f"decide({name}) = {got}, want {want}")

    def test_recorded(self):
        cases = [
            # (pull request, kind, who, reason, since)
            (1088, "draft", ["britaniar"], "Draft", "2026-12-07T23:33:51Z"),
            (953, "blocked", [], "Blocked by #951", "2026-12-02T21:25:30Z"),
            (946, "blocked", [], "Blocked by #1072", "2026-12-02T21:25:20Z"),
            (897, "blocked", [], "Blocked by #894", "2026-09-08T21:45:10Z"),
            (1053, "author", ["NopeCharon"], "Has merge conflicts", "2026-11-12T07:56:26Z"),
            (1083, "author", ["britaniar"], "Failing checks: unit-and-integration-tests", "2026-12-07T23:20:06Z"),
            # markdown-link-check also fails here, but only the test failure is named.
            (888, "author", ["ytimocin"], "Failing checks: unit-and-integration-tests", "2026-12-01T20:10:38Z"),
            (1072, "author", ["ytimocin"], "2 open review thread(s) need an answer", "2026-12-07T15:55:42Z"),
            (954, "reviewer", ["sjwaight"], "New commits since changes were requested", "2026-10-12T20:53:49Z"),
            # Only markdown-link-check fails, which is advisory, so the reviewer is next.
            (930, "reviewer", ["sjwaight"], "New commits since changes were requested", "2026-12-01T20:10:19Z"),
            (867, "reviewer", ["michaelawyu", "ytimocin"], "New commits since the last review comments", "2026-10-07T15:48:49Z"),
            # Waits from when michaelawyu was asked, not from when the pull request was opened.
            (900, "reviewer", ["michaelawyu"], "Review requested", "2026-09-08T22:17:31Z"),
            (894, "reviewer", [], "Needs more approvals", "2026-11-25T04:05:15Z"),
            (886, "merge", [], "Approved and green", "2026-10-12T14:30:00Z"),
            (1087, "unassigned", [], "Only the team kubefleet-maintainers is requested", "2026-12-07T23:32:35Z"),
            (385, "unassigned", [], "No reviewer requested", "2025-12-23T02:27:08Z"),
            # Says "Stacked on #823", but #823 is no longer open.
            (824, "unassigned", [], "No reviewer requested", "2026-08-13T21:53:06Z"),
        ]
        for number, kind, who, reason, since in cases:
            with self.subTest(pr=number):
                self.check(f"#{number}", PULLS[number], (kind, who, reason, since))

    def test_recorded_review_list(self):
        # michaelawyu approved #946 and then commented. The approval is what counts.
        got = build.decide(PULLS[946])["reviewed"]
        want = [{"login": "michaelawyu", "state": "APPROVED"}]
        self.assertEqual(got, want, f"decide(#946) reviewed = {got}, want {want}")

    def test_checks(self):
        approved = "2026-10-12T14:30:00Z"
        pushed = "2026-10-07T15:34:13Z"
        cases = [
            # (name, pull request, (kind, who, reason, since))
            ("approved while checks run", checks(pull(886), "PENDING"), ("merge", [], "Approved, checks still running", approved)),
            ("approved while checks are expected", checks(pull(886), "EXPECTED"), ("merge", [], "Approved, checks still running", approved)),
            ("approved with a failing test", checks(pull(886), "FAILURE", [("e2e-tests (default)", "FAILURE")]),
             ("author", ["weng271190436"], "Failing checks: e2e-tests (default)", pushed)),
            ("a check that timed out", checks(pull(886), "FAILURE", [("Lint", "TIMED_OUT")]),
             ("author", ["weng271190436"], "Failing checks: Lint", pushed)),
            ("a commit status in error", checks(pull(886), "ERROR", statuses=[("DCO", "ERROR")]),
             ("author", ["weng271190436"], "Failing checks: DCO", pushed)),
            ("only advisory checks fail", checks(pull(886), "FAILURE", [("codecov/patch", "FAILURE"), ("markdown-link-check", "FAILURE")]),
             ("merge", [], "Approved and green", approved)),
            ("an advisory check fails while a test still runs",
             checks(pull(886), "FAILURE", [("markdown-link-check", "FAILURE"), ("e2e-tests (default)", None)]),
             ("merge", [], "Approved, checks still running", approved)),
            ("an advisory check fails while a commit status is pending",
             checks(pull(886), "FAILURE", [("markdown-link-check", "FAILURE")], [("DCO", "PENDING")]),
             ("merge", [], "Approved, checks still running", approved)),
            ("an advisory check fails while a commit status is expected",
             checks(pull(886), "FAILURE", [("markdown-link-check", "FAILURE")], [("DCO", "EXPECTED")]),
             ("merge", [], "Approved, checks still running", approved)),
            ("an advisory check fails and a commit status passed",
             checks(pull(886), "FAILURE", [("markdown-link-check", "FAILURE")], [("DCO", "SUCCESS")]),
             ("merge", [], "Approved and green", approved)),
            ("an advisory check fails while another advisory check runs",
             checks(pull(886), "FAILURE", [("markdown-link-check", "FAILURE"), ("codecov/patch", None)]),
             ("merge", [], "Approved and green", approved)),
            ("merge conflicts come before failing checks",
             checks(pull(886, mergeable="CONFLICTING"), "FAILURE", [("Lint", "FAILURE")]),
             ("author", ["weng271190436"], "Has merge conflicts", pushed)),
            ("approved with no checks at all",
             pull(886, commits={"nodes": [{"commit": {"committedDate": pushed, "statusCheckRollup": None}}]}),
             ("merge", [], "Approved and green", approved)),
            ("the failing check is past the list", checks(pull(886), "FAILURE"),
             ("author", ["weng271190436"], "Failing checks: " + build.UNLISTED_CHECK, pushed)),
        ]
        for name, pr, want in cases:
            with self.subTest(name):
                self.check(name, pr, want)

    def test_reviews(self):
        asked_at = "2026-10-13T09:00:00Z"
        team_only = ("unassigned", [], "Only the team kubefleet-maintainers is requested", "2026-12-07T23:32:35Z")
        cases = [
            # (name, pull request, (kind, who, reason, since))
            ("changes requested and no commit since",
             committed(pull(954), "2026-10-01T00:00:00Z"),
             ("author", ["aarvnd"], "Changes requested by sjwaight", "2026-10-12T00:51:26Z")),
            ("asked again after a change request, and the reviewer commented since",
             reviews(asked(committed(pull(954), "2026-10-01T00:00:00Z"), "sjwaight", asked_at),
                     latest=[("sjwaight", "COMMENTED", "2026-10-14T00:00:00Z")]),
             ("author", ["aarvnd"], "Changes requested by sjwaight", "2026-10-14T00:00:00Z")),
            ("new commits after a change request, and the reviewer commented since",
             reviews(pull(954), latest=[("sjwaight", "COMMENTED", "2026-10-14T00:00:00Z")]),
             ("author", ["aarvnd"], "Changes requested by sjwaight", "2026-10-14T00:00:00Z")),
            ("a commit, then the reviewer commented, then was asked again, then commented",
             reviews(asked(committed(pull(954), "2026-10-13T00:00:00Z"), "sjwaight", "2026-10-15T00:00:00Z"),
                     latest=[("sjwaight", "COMMENTED", "2026-10-16T00:00:00Z")]),
             ("author", ["aarvnd"], "Changes requested by sjwaight", "2026-10-16T00:00:00Z")),
            ("a commit, then the reviewer commented, then was asked again",
             reviews(asked(committed(pull(954), "2026-10-13T00:00:00Z"), "sjwaight", "2026-10-15T00:00:00Z"),
                     latest=[("sjwaight", "COMMENTED", "2026-10-14T00:00:00Z")]),
             ("reviewer", ["sjwaight"], "Review requested again after changes were requested", "2026-10-15T00:00:00Z")),
            ("two change requests, nothing pushed since either",
             reviews(committed(pull(954), "2026-10-01T00:00:00Z"),
                     opinions=[("sjwaight", "CHANGES_REQUESTED", "2026-10-12T00:51:26Z"),
                               ("michaelawyu", "CHANGES_REQUESTED", "2026-10-14T00:00:00Z")]),
             ("author", ["aarvnd"], "Changes requested by sjwaight, michaelawyu", "2026-10-12T00:51:26Z")),
            ("a commit made the same second as the change request",
             committed(pull(954), "2026-10-12T00:51:26Z"),
             ("author", ["aarvnd"], "Changes requested by sjwaight", "2026-10-12T00:51:26Z")),
            ("asked again after a change request, with no commit",
             asked(committed(pull(954), "2026-10-01T00:00:00Z"), "sjwaight", asked_at),
             ("reviewer", ["sjwaight"], "Review requested again after changes were requested", asked_at)),
            ("a commit the same second as the change request, then asked again",
             asked(committed(pull(954), "2026-10-12T00:51:26Z"), "sjwaight", asked_at),
             ("reviewer", ["sjwaight"], "Review requested again after changes were requested", asked_at)),
            ("two approvals wait from the newer one",
             reviews(pull(886), opinions=[("michaelawyu", "APPROVED", "2026-10-12T14:30:00Z"), ("britaniar", "APPROVED", "2026-10-10T00:00:00Z")]),
             ("merge", [], "Approved and green", "2026-10-12T14:30:00Z")),
            ("two reviewers requested wait from the first request",
             asked(requests(pull(900), actor("michaelawyu"), actor("britaniar")), "britaniar", "2026-09-10T00:00:00Z"),
             ("reviewer", ["britaniar", "michaelawyu"], "Review requested", "2026-09-08T22:17:31Z")),
            ("an approval followed by a comment from the same reviewer",
             reviews(pull(894), latest=[("serbrech", "COMMENTED", "2026-11-26T00:00:00Z")]),
             ("reviewer", [], "Needs more approvals", "2026-11-25T04:05:15Z")),
            ("approved with no review decision, as when no review is required",
             pull(894, reviewDecision=None),
             ("merge", [], "Approved and green", "2026-11-25T04:05:15Z")),
            ("approved by GitHub, but no person's approval is left",
             reviews(pull(886), latest=[], opinions=[(None, "APPROVED", "2026-10-12T14:30:00Z")]),
             ("merge", [], "Approved and green", "2026-10-07T15:34:13Z")),
            ("the author reviewed their own pull request",
             reviews(pull(1087), latest=[("ytimocin", "CHANGES_REQUESTED", "2026-12-08T00:00:00Z")],
                     opinions=[("ytimocin", "CHANGES_REQUESTED", "2026-12-08T00:00:00Z")]),
             team_only),
            ("a deleted user approved",
             reviews(pull(1087), latest=[(None, "APPROVED", "2026-12-08T00:00:00Z")],
                     opinions=[(None, "APPROVED", "2026-12-08T00:00:00Z")]),
             team_only),
            ("a bot is the only requested reviewer",
             requests(pull(1087), actor("copilot-pull-request-reviewer", "Bot")),
             ("unassigned", [], "No reviewer requested", "2026-12-07T23:32:35Z")),
        ]
        for name, pr, want in cases:
            with self.subTest(name):
                self.check(name, pr, want)

    def test_threads(self):
        author, reviewer, bot = actor("ytimocin"), actor("michaelawyu"), actor("copilot-pull-request-reviewer", "Bot")
        cases = [
            # (name, pull request, (kind, who, reason, since))
            ("the author answered every thread",
             threads(pull(1072), thread(reviewer, author, "2026-12-07T17:00:00Z")),
             ("reviewer", ["michaelawyu"], "The author answered the open review thread(s)", "2026-12-07T17:00:00Z")),
            ("the author answered two threads",
             threads(pull(1072), thread(reviewer, author, "2026-12-07T18:00:00Z"), thread(reviewer, author, "2026-12-07T17:00:00Z")),
             ("reviewer", ["michaelawyu"], "The author answered the open review thread(s)", "2026-12-07T17:00:00Z")),
            ("the author opened a thread and answered it last",
             threads(pull(1072), thread(author, author, "2026-12-07T17:00:00Z")),
             ("author", ["ytimocin"], "Review comments from michaelawyu", "2026-12-07T16:00:44Z")),
            ("only a bot opened a thread",
             threads(pull(1072), thread(bot, bot, "2026-12-07T17:00:00Z")),
             ("author", ["ytimocin"], "Review comments from michaelawyu", "2026-12-07T16:00:44Z")),
            ("every thread is resolved and nothing was pushed",
             threads(pull(1072), thread(reviewer, reviewer, "2026-12-07T15:55:42Z", resolved=True)),
             ("reviewer", ["michaelawyu"], "The review threads are resolved", "2026-12-07T16:00:44Z")),
            ("one reviewer's threads are resolved and another commented with no thread",
             reviews(threads(pull(1072), thread(reviewer, reviewer, "2026-12-07T15:55:42Z", resolved=True)),
                     latest=[("michaelawyu", "COMMENTED", "2026-12-07T16:20:00Z"), ("serbrech", "COMMENTED", "2026-12-07T16:10:00Z")]),
             ("author", ["ytimocin"], "Review comments from serbrech", "2026-12-07T16:10:00Z")),
            ("review comments with no thread and nothing pushed",
             threads(pull(1072)),
             ("author", ["ytimocin"], "Review comments from michaelawyu", "2026-12-07T16:00:44Z")),
            ("a commit made the same second as the review comments",
             committed(threads(pull(1072)), "2026-12-07T16:00:44Z"),
             ("author", ["ytimocin"], "Review comments from michaelawyu", "2026-12-07T16:00:44Z")),
            ("a commit after the review comments",
             committed(threads(pull(1072)), "2026-12-07T16:00:45Z"),
             ("reviewer", ["michaelawyu"], "New commits since the last review comments", "2026-12-07T16:00:45Z")),
            ("an approval after the last reply settles the thread",
             threads(pull(886), thread(reviewer, actor("weng271190436"), "2026-10-11T00:00:00Z")),
             ("merge", [], "Approved and green", "2026-10-12T14:30:00Z")),
            ("the opener replied last and then approved",
             threads(pull(886), thread(reviewer, reviewer, "2026-10-11T00:00:00Z")),
             ("merge", [], "Approved and green", "2026-10-12T14:30:00Z")),
            ("a reply the same second as the approval keeps the thread open",
             threads(pull(886), thread(reviewer, actor("weng271190436"), "2026-10-12T14:30:00Z")),
             ("reviewer", ["michaelawyu"], "The author answered the open review thread(s)", "2026-10-12T14:30:00Z")),
            ("another reviewer asked last, so the opener's approval does not settle it",
             threads(pull(886), thread(reviewer, actor("britaniar"), "2026-10-11T00:00:00Z")),
             ("author", ["weng271190436"], "1 open review thread(s) need an answer", "2026-10-11T00:00:00Z")),
            ("a reply after the approval reopens the thread",
             threads(pull(886), thread(reviewer, actor("weng271190436"), "2026-10-13T00:00:00Z")),
             ("reviewer", ["michaelawyu"], "The author answered the open review thread(s)", "2026-10-13T00:00:00Z")),
        ]
        for name, pr, want in cases:
            with self.subTest(name):
                self.check(name, pr, want)

    def test_draft_wins(self):
        self.check("a draft that is also stacked", pull(953, isDraft=True), ("draft", ["ytimocin"], "Draft", "2026-12-02T21:25:30Z"))


class FindBlockersTest(unittest.TestCase):

    def test_find_blockers(self):
        cases = [
            # (name, pull request, open pull requests, want)
            ("stacked on another branch", PULLS[951], OPEN, [950]),
            ("two pull requests on one base", PULLS[896], OPEN, [894]),
            ("the bottom of a stack", PULLS[1072], OPEN, []),
            ("names a pull request that is not open", PULLS[824], OPEN, []),
            ("targets main", PULLS[1087], OPEN, []),
            ("says depends on", pull(1087, body="Depends on #1072 for the API."), OPEN, [1072]),
            ("names itself", pull(1087, body="Stacked on #1087"), OPEN, []),
            ("mentions without a keyword", pull(1087, body="See #1072 for context."), OPEN, []),
            ("targets its own branch", pull(1087, baseRefName=PULLS[1087]["headRefName"]), OPEN, []),
            ("another pull request's branch is called main", PULLS[1087],
             OPEN + [pull(824, number=1, headRefName=MAIN)], []),
            ("the base is a fork's branch of the same name", pull(951, body=""),
             [pull(950, isCrossRepository=True) if p["number"] == 950 else p for p in OPEN], []),
        ]
        for name, pr, open_prs, want in cases:
            with self.subTest(name):
                got = build.find_blockers(pr, open_prs, MAIN)
                self.assertEqual(got, want, f"find_blockers({name}) = {got}, want {want}")


class SplitChecksTest(unittest.TestCase):

    def test_split_checks(self):
        cases = [
            # (name, pull request, blocking, advisory)
            ("test and link check fail", PULLS[888], ["unit-and-integration-tests"], ["markdown-link-check"]),
            ("only the link check fails", PULLS[930], [], ["markdown-link-check"]),
            ("nothing fails", PULLS[886], [], []),
            ("cancelled and a status error", checks(pull(886), "FAILURE", [("Lint", "CANCELLED")], [("DCO", "ERROR")]), ["DCO", "Lint"], []),
            ("failed with nothing listed", checks(pull(886), "FAILURE"), [build.UNLISTED_CHECK], []),
            ("errored with nothing listed", checks(pull(886), "ERROR"), [build.UNLISTED_CHECK], []),
            ("action required and a startup failure", checks(pull(886), "FAILURE", [("Build", "ACTION_REQUIRED"), ("Deploy", "STARTUP_FAILURE")]),
             ["Build", "Deploy"], []),
        ]
        for name, pr, blocking, advisory in cases:
            with self.subTest(name):
                got_blocking, got_advisory, _ = build.split_checks(pr)
                self.assertEqual((got_blocking, got_advisory), (blocking, advisory),
                                 f"split_checks({name}) = {got_blocking}, {got_advisory}, want {blocking}, {advisory}")


class AuthorTest(unittest.TestCase):

    def test_is_bot_author(self):
        cases = [
            ("a person", actor("ytimocin"), False),
            ("a deleted user", None, False),
            ("dependabot", actor("dependabot", "Bot"), True),
            ("a bot login", actor("renovate[bot]"), True),
            ("a known bot account", actor("Copilot"), True),
        ]
        for name, who, want in cases:
            with self.subTest(name):
                got = build.is_bot_author(who)
                self.assertEqual(got, want, f"is_bot_author({name}) = {got}, want {want}")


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
        for name, commits, reviewed, issue_authors, load, want in cases:
            with self.subTest(name):
                got = build.suggest("erin", maintainers | {"erin"}, active | {"erin"}, collections.Counter(commits),
                                    collections.Counter(reviewed), issue_authors, collections.Counter(load))
                self.assertEqual(got, want, f"suggest({name}) = {got}, want {want}")


if __name__ == "__main__":
    unittest.main()
