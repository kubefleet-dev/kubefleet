#!/usr/bin/env python3
"""Build the data for the review queue page.

Reads the open pull requests of a GitHub repository with the gh CLI, decides
who each one is waiting on, suggests reviewers from the history of the changed
files, and writes data.json and data.js next to this script. Open index.html
to see the result. Nothing is changed on GitHub.

Usage:
    python3 hack/review-queue/build.py
    python3 hack/review-queue/build.py --repo owner/name --checkout /path/to/clone --ref origin/main
"""

import argparse
import collections
import datetime
import json
import os
import re
import subprocess
import sys

HERE = os.path.dirname(os.path.abspath(__file__))

# Checks that are reported but never hold a pull request back. They fail on most
# pull requests for reasons the author does not control.
ADVISORY_CHECKS = frozenset({"markdown-link-check", "codecov/patch", "codecov/project"})

# A pull request that says one of these followed by #N waits on pull request N.
BLOCKER_TEXT = re.compile(r"\b(?:stacked on|depends on|blocked by|builds on|requires)\s+#(\d+)", re.IGNORECASE)

# Paths that say little about who knows the code.
NOISE = re.compile(r"(zz_generated|^config/crd/|^go\.(mod|sum)$|^charts/.*/crds/|^vendor/|\.md$)")

BOTS = frozenset({"copilot", "copilot-swe-agent", "copilot-pull-request-reviewer", "dependabot", "codecov"})

OPEN_QUERY = """
query($owner: String!, $name: String!, $after: String) {
  repository(owner: $owner, name: $name) {
    defaultBranchRef { name }
    pullRequests(states: OPEN, first: 20, after: $after, orderBy: {field: CREATED_AT, direction: DESC}) {
      pageInfo { hasNextPage endCursor }
      nodes {
        number title url body isDraft createdAt updatedAt mergeable reviewDecision
        baseRefName headRefName isCrossRepository additions deletions changedFiles
        author { login __typename }
        labels(first: 20) { nodes { name } }
        reviewRequests(first: 20) {
          nodes { requestedReviewer { __typename ... on User { login } ... on Bot { login } ... on Team { slug } } }
        }
        latestReviews(first: 30) { nodes { state submittedAt author { login __typename } } }
        latestOpinionatedReviews(first: 30) { nodes { state submittedAt author { login __typename } } }
        commits(last: 1) { nodes { commit { committedDate statusCheckRollup {
          state
          contexts(first: 100) { nodes { __typename ... on CheckRun { name conclusion } ... on StatusContext { context state } } }
        } } } }
        reviewThreads(last: 100) {
          nodes {
            isResolved isOutdated
            opener: comments(first: 1) { nodes { author { login __typename } } }
            latest: comments(last: 1) { nodes { createdAt author { login __typename } } }
          }
        }
        closingIssuesReferences(first: 5) { nodes { number title url author { login } } }
        files(first: 100) { nodes { path } }
        timelineItems(itemTypes: [REVIEW_REQUESTED_EVENT, READY_FOR_REVIEW_EVENT], last: 30) {
          nodes {
            __typename
            ... on ReadyForReviewEvent { createdAt }
            ... on ReviewRequestedEvent {
              createdAt
              requestedReviewer { __typename ... on User { login } ... on Team { slug } }
            }
          }
        }
      }
    }
  }
}
"""

MERGED_QUERY = """
query($owner: String!, $name: String!, $after: String) {
  repository(owner: $owner, name: $name) {
    pullRequests(states: MERGED, first: 25, after: $after, orderBy: {field: UPDATED_AT, direction: DESC}) {
      pageInfo { hasNextPage endCursor }
      nodes {
        author { login }
        files(first: 60) { nodes { path } }
        latestReviews(first: 20) { nodes { author { login __typename } } }
      }
    }
  }
}
"""

COMMITS_QUERY = """
query($owner: String!, $name: String!, $since: GitTimestamp!, $after: String) {
  repository(owner: $owner, name: $name) {
    defaultBranchRef { target { ... on Commit {
      history(first: 100, since: $since, after: $after) {
        pageInfo { hasNextPage endCursor }
        nodes { author { name user { login } } }
      }
    } } }
  }
}
"""


# ---------------------------------------------------------------------------
# The rules. These functions only read their arguments, so the tests call them
# with recorded pull requests.
# ---------------------------------------------------------------------------

def is_bot(actor):
    """True for bots. A missing actor is a deleted user, which counts as a bot in reviews and threads."""
    if not actor:
        return True
    login = actor.get("login", "")
    return actor.get("__typename") == "Bot" or login.endswith("[bot]") or login.lower() in BOTS


def is_bot_author(actor):
    """True when a pull request was opened by a bot. A deleted user's pull request is still shown."""
    return actor is not None and is_bot(actor)


def login_of(actor):
    return (actor or {}).get("login", "ghost")


def last_commit(pr):
    nodes = pr["commits"]["nodes"]
    return nodes[0]["commit"] if nodes else {}


# A failing rollup whose failing check is not in the fetched list.
UNLISTED_CHECK = "a check not listed here"


def split_checks(pr):
    """Returns (failing checks that block, failing checks that are advisory, rollup state)."""
    rollup = last_commit(pr).get("statusCheckRollup") or {}
    blocking, advisory, running = set(), set(), False
    for check in (rollup.get("contexts") or {}).get("nodes", []):
        name = check.get("name") or check.get("context") or ""
        failed = check.get("conclusion") in ("FAILURE", "TIMED_OUT", "CANCELLED", "ACTION_REQUIRED", "STARTUP_FAILURE") \
            or check.get("state") in ("FAILURE", "ERROR")
        if failed:
            (advisory if name in ADVISORY_CHECKS else blocking).add(name)
        elif name not in ADVISORY_CHECKS and (check.get("state") in ("PENDING", "EXPECTED")
                                              or (check.get("__typename") == "CheckRun" and check.get("conclusion") is None)):
            running = True
    state = rollup.get("state")
    if state in ("FAILURE", "ERROR") and not blocking:
        if not advisory:
            # The list of checks is capped. When the rollup failed and no listed check did, one past the cap failed.
            blocking.add(UNLISTED_CHECK)
        elif running:
            # Only advisory checks failed, so the rollup hides the checks that are still running.
            state = "PENDING"
    return sorted(blocking), sorted(advisory), state


def find_blockers(pr, open_prs, default_branch="main"):
    """Returns the numbers of the other open pull requests this one waits on.

    A pull request waits on another when it targets that pull request's branch
    (a stacked pull request) or when its description says "stacked on #N",
    "depends on #N", "blocked by #N", "builds on #N" or "requires #N".
    """
    numbers = {p["number"] for p in open_prs}
    blockers = set()
    if pr["baseRefName"] != default_branch:
        for other in open_prs:
            if other["headRefName"] == pr["baseRefName"] and not other["isCrossRepository"] and other["number"] != pr["number"]:
                blockers.add(other["number"])
    for match in BLOCKER_TEXT.finditer(pr.get("body") or ""):
        n = int(match.group(1))
        if n in numbers and n != pr["number"]:
            blockers.add(n)
    return sorted(blockers)


def decide(pr, blockers=()):
    """Decides who a pull request is waiting on. The first rule that matches wins.

    The time of the last push is taken from the date of the last commit, which
    is when the commit was made, not when it was pushed.
    """
    author = login_of(pr["author"])
    pushed = last_commit(pr).get("committedDate") or pr["createdAt"]
    failing, advisory, checks = split_checks(pr)

    def human(nodes):
        return [r for r in nodes if not is_bot(r["author"]) and r["author"]["login"] != author]

    # latestReviews holds each reviewer's newest review of any kind, so a comment hides an
    # earlier approval. latestOpinionatedReviews holds the newest approval or change request.
    latest = human(pr["latestReviews"]["nodes"])
    opinions = human(pr["latestOpinionatedReviews"]["nodes"])
    opinion_of = {r["author"]["login"]: r for r in opinions}
    latest_at = {r["author"]["login"]: r["submittedAt"] for r in latest}

    requested, teams, requested_at = [], [], {}
    for node in pr["reviewRequests"]["nodes"]:
        who = node["requestedReviewer"] or {}
        if who.get("__typename") == "Team":
            teams.append(who["slug"])
        elif who.get("login") and not is_bot(who):
            requested.append(who["login"])
    ready_at = pr["createdAt"]
    for event in pr["timelineItems"]["nodes"]:
        if event["__typename"] == "ReadyForReviewEvent":
            ready_at = event["createdAt"]
        else:
            who = event.get("requestedReviewer") or {}
            if who.get("login"):
                requested_at[who["login"]] = event["createdAt"]

    shown = {r["author"]["login"]: r["state"] for r in latest}
    shown.update({login: r["state"] for login, r in opinion_of.items()})

    def verdict(kind, who, reason, since):
        return {
            "kind": kind, "who": sorted(set(who)), "reason": reason, "since": since,
            "blockedBy": list(blockers), "requested": sorted(requested), "teams": sorted(teams),
            "checks": checks, "failing": failing, "advisory": advisory,
            "reviewed": [{"login": login, "state": state} for login, state in sorted(shown.items())],
        }

    if pr["isDraft"]:
        return verdict("draft", [author], "Draft", ready_at)
    if blockers:
        return verdict("blocked", [], "Blocked by " + ", ".join(f"#{n}" for n in blockers), ready_at)
    if pr["mergeable"] == "CONFLICTING":
        return verdict("author", [author], "Has merge conflicts", pushed)
    if failing:
        return verdict("author", [author], "Failing checks: " + ", ".join(failing), pushed)

    # A change request is answered by a new commit, or by asking that reviewer again. The
    # reviewer answers in turn with any later review, such as a comment.
    blocking = [r for r in opinions if r["state"] == "CHANGES_REQUESTED"]
    if blocking:
        def answered_at(r):
            return max(r["submittedAt"], latest_at.get(r["author"]["login"], ""))
        fresh = [r for r in blocking
                 if pushed <= answered_at(r) and requested_at.get(r["author"]["login"], "") <= answered_at(r)]
        if fresh:
            return verdict("author", [author], "Changes requested by " + ", ".join(r["author"]["login"] for r in fresh),
                           min(answered_at(r) for r in fresh))
        if any(pushed > answered_at(r) for r in blocking):
            return verdict("reviewer", [r["author"]["login"] for r in blocking], "New commits since changes were requested", pushed)
        return verdict("reviewer", [r["author"]["login"] for r in blocking], "Review requested again after changes were requested",
                       max(requested_at.get(r["author"]["login"], pushed) for r in blocking))

    approved_at = {login: r["submittedAt"] for login, r in opinion_of.items() if r["state"] == "APPROVED"}
    owed_by_author, owed_by_reviewer = [], []
    threads_of = collections.Counter()
    for thread in pr["reviewThreads"]["nodes"]:
        if not thread["opener"]["nodes"] or not thread["latest"]["nodes"]:
            continue
        opener, last = thread["opener"]["nodes"][0], thread["latest"]["nodes"][0]
        if is_bot(opener["author"]):
            continue
        threads_of[opener["author"]["login"]] += 1
        if thread["isResolved"] or thread["isOutdated"]:
            continue
        opened_by, last_by = opener["author"]["login"], login_of(last["author"])
        # The opener's approval after the last reply settles the thread, unless someone
        # else asked the last question in it.
        if last_by in (author, opened_by) and approved_at.get(opened_by, "") > last["createdAt"]:
            continue
        if last_by == author:
            if opened_by != author:
                owed_by_reviewer.append((opened_by, last["createdAt"]))
        else:
            owed_by_author.append((last_by, last["createdAt"]))
    if owed_by_author:
        return verdict("author", [author], f"{len(owed_by_author)} open review thread(s) need an answer",
                       min(t for _, t in owed_by_author))
    if owed_by_reviewer:
        return verdict("reviewer", [w for w, _ in owed_by_reviewer], "The author answered the open review thread(s)",
                       min(t for _, t in owed_by_reviewer))

    approvals = [r for r in opinions if r["state"] == "APPROVED"]
    if pr["reviewDecision"] == "APPROVED" or (pr["reviewDecision"] is None and approvals):
        since = max((r["submittedAt"] for r in approvals), default=pushed)
        if checks in ("PENDING", "EXPECTED"):
            return verdict("merge", [], "Approved, checks still running", since)
        return verdict("merge", [], "Approved and green", since)

    if requested:
        return verdict("reviewer", requested, "Review requested", min(requested_at.get(l, ready_at) for l in requested))

    # Reviewers who only commented. One who also approved is counted as an approval above.
    commented = [r for r in latest if r["state"] == "COMMENTED" and r["author"]["login"] not in opinion_of]
    if commented:
        newest = max(r["submittedAt"] for r in commented)
        names = sorted({r["author"]["login"] for r in commented})
        if pushed > newest:
            return verdict("reviewer", names, "New commits since the last review comments", pushed)
        # Every open thread was handled above, so a reviewer with threads has had them all resolved.
        # A reviewer with no thread left comments the author still has to act on.
        unsettled = [r for r in commented if not threads_of[r["author"]["login"]]]
        if not unsettled:
            return verdict("reviewer", names, "The review threads are resolved", newest)
        return verdict("author", [author], "Review comments from " + ", ".join(sorted({r["author"]["login"] for r in unsettled})),
                       max(r["submittedAt"] for r in unsettled))
    if approvals:
        return verdict("reviewer", [], "Needs more approvals", max(r["submittedAt"] for r in approvals))

    reason = "No reviewer requested" if not teams else "Only the team " + ", ".join(teams) + " is requested"
    return verdict("unassigned", [], reason, ready_at)


def suggest(author, maintainers, active, commits, reviews, issue_authors, load, limit=2):
    """Ranks the maintainers who know the changed files. Busy reviewers rank lower."""
    scores = {}
    for login in (maintainers & active) - {author}:
        score = commits[login] + reviews[login] + (5 if login in issue_authors else 0)
        if score:
            scores[login] = score - 0.5 * load[login]
    return [login for login, _ in sorted(scores.items(), key=lambda kv: (-kv[1], kv[0]))[:limit]]


# ---------------------------------------------------------------------------
# Reading GitHub and git.
# ---------------------------------------------------------------------------

def run(cmd):
    return subprocess.run(cmd, check=True, capture_output=True, text=True).stdout


def graphql(query, **variables):
    cmd = ["gh", "api", "graphql", "-f", "query=" + query]
    for key, value in variables.items():
        if value is not None:
            cmd += ["-f", f"{key}={value}"]
    return json.loads(run(cmd))["data"]["repository"]


def fetch_open(owner, name):
    prs, after, default_branch = [], None, "main"
    while True:
        repo = graphql(OPEN_QUERY, owner=owner, name=name, after=after)
        default_branch = repo["defaultBranchRef"]["name"]
        page = repo["pullRequests"]
        prs += page["nodes"]
        if not page["pageInfo"]["hasNextPage"]:
            return prs, default_branch
        after = page["pageInfo"]["endCursor"]


def fetch_review_history(owner, name, pages=6):
    """Returns {path: Counter(login)} of who reviewed the recently merged pull requests."""
    paths, after = collections.defaultdict(collections.Counter), None
    for _ in range(pages):
        page = graphql(MERGED_QUERY, owner=owner, name=name, after=after)["pullRequests"]
        for pr in page["nodes"]:
            reviewers = {r["author"]["login"] for r in pr["latestReviews"]["nodes"] if not is_bot(r["author"])}
            reviewers.discard(login_of(pr["author"]))
            for f in pr["files"]["nodes"]:
                if not NOISE.search(f["path"]):
                    for login in reviewers:
                        paths[f["path"]][login] += 1
        if not page["pageInfo"]["hasNextPage"]:
            break
        after = page["pageInfo"]["endCursor"]
    return paths


def fetch_commit_logins(owner, name, days=365):
    """Returns {git author name: GitHub login} from the default branch history."""
    since = (datetime.datetime.now(datetime.timezone.utc) - datetime.timedelta(days=days)).strftime("%Y-%m-%dT%H:%M:%SZ")
    names, after = {}, None
    for _ in range(30):
        history = graphql(COMMITS_QUERY, owner=owner, name=name, since=since, after=after)["defaultBranchRef"]["target"]["history"]
        for node in history["nodes"]:
            author = node["author"] or {}
            if author.get("name") and (author.get("user") or {}).get("login"):
                names.setdefault(author["name"], author["user"]["login"])
        if not history["pageInfo"]["hasNextPage"]:
            break
        after = history["pageInfo"]["endCursor"]
    return names


def cached(repo, key, fetch):
    """Keeps a fetched value for the rest of the day, so local runs stay fast."""
    path = os.path.join(HERE, ".cache.json")
    today = datetime.date.today().isoformat()
    cache = {}
    if os.path.exists(path):
        with open(path, encoding="utf-8") as f:
            cache = json.load(f)
    if cache.get("day") != today or cache.get("repo") != repo:
        cache = {"day": today, "repo": repo}
    if key not in cache:
        cache[key] = fetch()
        with open(path, "w", encoding="utf-8") as f:
            json.dump(cache, f)
    return cache[key]


def read_maintainers(checkout):
    """Returns ({login}, {name in the table: login}) from MAINTAINERS.md."""
    logins, names = set(), {}
    path = os.path.join(checkout, "MAINTAINERS.md")
    if os.path.exists(path):
        with open(path, encoding="utf-8") as f:
            for line in f:
                m = re.search(r"^\|\s*([^|]+?)\s*\|.*github\.com/([A-Za-z0-9-]+)", line)
                if m:
                    logins.add(m.group(2))
                    names[m.group(1)] = m.group(2)
    return logins, names


def git_authors(checkout, ref, since, paths=()):
    cmd = ["git", "-C", checkout, "log", ref, f"--since={since}", "--no-merges", "--format=%an"]
    if paths:
        cmd += ["--"] + list(paths)
    try:
        return [a for a in run(cmd).split("\n") if a]
    except subprocess.CalledProcessError:
        return []


def viewer():
    """The login of whoever runs the script locally, so the page opens on their own queue."""
    if os.environ.get("CI"):
        return ""
    try:
        return run(["gh", "api", "user", "-q", ".login"]).strip()
    except (subprocess.CalledProcessError, FileNotFoundError):
        return ""


def build(args):
    owner, name = args.repo.split("/")
    checkout = os.path.abspath(args.checkout)
    try:
        run(["git", "-C", checkout, "rev-parse", "--verify", "--quiet", args.ref + "^{commit}"])
    except subprocess.CalledProcessError:
        sys.exit(f"{args.ref} is not a commit in {checkout}. Pass --ref, for example --ref HEAD.")
    maintainers, names = read_maintainers(checkout)
    names = {**cached(args.repo, "logins", lambda: fetch_commit_logins(owner, name)), **names}
    reviewed = {p: collections.Counter(c) for p, c in cached(args.repo, "reviews", lambda: fetch_review_history(owner, name)).items()}
    raw, default_branch = fetch_open(owner, name)

    recent = {names[a] for a in git_authors(checkout, args.ref, "120 days ago") if a in names}
    active = recent | {login for c in reviewed.values() for login in c}

    items = []
    for pr in raw:
        item = {
            "number": pr["number"], "title": pr["title"], "url": pr["url"], "author": login_of(pr["author"]),
            "bot": is_bot_author(pr["author"]), "createdAt": pr["createdAt"], "updatedAt": pr["updatedAt"],
            "base": pr["baseRefName"], "additions": pr["additions"], "deletions": pr["deletions"], "files": pr["changedFiles"],
            "labels": [l["name"] for l in pr["labels"]["nodes"]],
            "issues": [{"number": i["number"], "title": i["title"], "url": i["url"], "author": login_of(i["author"])}
                       for i in pr["closingIssuesReferences"]["nodes"]],
        }
        item.update(decide(pr, find_blockers(pr, raw, default_branch)))
        item["_paths"] = [f["path"] for f in pr["files"]["nodes"]]
        items.append(item)

    blocks = collections.defaultdict(list)
    for item in items:
        for n in item["blockedBy"]:
            blocks[n].append(item["number"])
    load = collections.Counter(login for item in items if item["kind"] == "reviewer" for login in item["who"])

    for item in items:
        paths = item.pop("_paths")
        item["blocks"] = sorted(blocks[item["number"]])
        kept = [p for p in paths if not NOISE.search(p)]
        item["areas"] = [a for a, _ in collections.Counter("/".join(p.split("/")[:3]) for p in kept).most_common()]
        item["touched"], item["suggested"] = [], []
        if item["bot"]:
            continue
        commits = collections.Counter(names.get(a, a) for a in git_authors(checkout, args.ref, "12 months ago", kept[:40])
                                      if "[bot]" not in a and a.lower() not in BOTS) if kept else collections.Counter()
        reviews = collections.Counter()
        for path in kept:
            reviews.update(reviewed.get(path, {}))
        people = (set(commits) | set(reviews)) - {item["author"]}
        logins = set(names.values()) | set(reviews)
        item["touched"] = [
            {"who": w, "login": w in logins, "commits": commits[w], "reviews": reviews[w], "active": w in active}
            for w in sorted(people, key=lambda w: (-(commits[w] + reviews[w]), w))[:6]
        ]
        if item["kind"] in ("unassigned", "reviewer") and not item["who"]:
            issue_authors = {i["author"] for i in item["issues"]}
            item["suggested"] = suggest(item["author"], maintainers, active, commits, reviews, issue_authors, load)

    return {
        "repo": args.repo,
        "generatedAt": datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "viewer": viewer(),
        "maintainers": sorted(maintainers),
        "advisoryChecks": sorted(ADVISORY_CHECKS),
        "pulls": items,
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--repo", default="kubefleet-dev/kubefleet")
    parser.add_argument("--checkout", default=os.path.join(HERE, "..", ".."), help="local clone, read for the file history")
    parser.add_argument("--ref", default="origin/main", help="ref to read the file history from")
    parser.add_argument("--out", default=HERE, help="folder to write data.json and data.js to")
    args = parser.parse_args()

    data = build(args)
    text = json.dumps(data, indent=1)
    os.makedirs(args.out, exist_ok=True)
    with open(os.path.join(args.out, "data.json"), "w", encoding="utf-8") as f:
        f.write(text + "\n")
    # A page opened from disk cannot fetch a file, so the same data is also written as a script.
    with open(os.path.join(args.out, "data.js"), "w", encoding="utf-8") as f:
        f.write("window.QUEUE = " + text.replace("</", "<\\/") + ";\n")

    kinds = collections.Counter(p["kind"] for p in data["pulls"] if not p["bot"])
    print(f"{args.repo}: {len(data['pulls'])} open pull requests ({sum(p['bot'] for p in data['pulls'])} from bots)")
    for kind in ("unassigned", "reviewer", "author", "blocked", "merge", "draft"):
        print(f"  {kind:<10} {kinds[kind]}")
    print("Page: " + os.path.join(HERE, "index.html"))


if __name__ == "__main__":
    try:
        main()
    except subprocess.CalledProcessError as err:
        sys.exit(f"command failed: {' '.join(err.cmd[:4])}\n{err.stderr}")
