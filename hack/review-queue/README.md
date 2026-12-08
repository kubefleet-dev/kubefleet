# Review queue

A page that lists the open pull requests and shows who each one is waiting on.
It also suggests reviewers for the pull requests that have none, and draws
stacked pull requests as a ladder.

Nothing here changes GitHub. The page only reads.

## Run it locally

You need Python 3 and the `gh` CLI, logged in.

```bash
make review-queue
```

This builds the page with the rules and the page in your checkout, then opens
it. Run it again after changing `build.py` or `index.html` to see the change.
The pull requests always come from GitHub. Without `make`, run
`python3 hack/review-queue/build.py` and open `hack/review-queue/index.html`.

The page opens on your own queue, because the script asks `gh` who you are.
Anyone else can pick their name under **You are**, or open a link that ends
with `#me=<login>`. The page remembers the choice in the browser.

## How it decides who is next

The first rule that matches wins.

| Rule | Waiting on |
| --- | --- |
| The pull request is a draft | The author |
| It is stacked on another open pull request | That pull request |
| It has merge conflicts | The author |
| A check fails | The author |
| Changes were requested and nothing changed since | The author |
| Changes were requested, then new commits came or the reviewer was asked again | The reviewer |
| A review thread has a reply from a reviewer last | The author |
| A review thread has a reply from the author last | The reviewer |
| It is approved | Any maintainer, to merge |
| A reviewer is requested by name | That reviewer |
| A reviewer commented and new commits came after | The reviewer |
| A reviewer commented and all of their threads are resolved | The reviewer |
| A reviewer commented and nothing else happened | The author |
| Nobody is requested by name | Nobody, so reviewers are suggested |

A reviewer's approval or change request still counts after they comment
again. A thread does not count once the reviewer who opened it approved after
the last reply, unless another reviewer wrote that reply. When some reviewers
had their threads resolved and others left comments with no thread, the author
is next.

One known gap: when a reviewer's earlier threads are all resolved and they then
leave a new comment with no thread, the page says it waits on that reviewer,
not the author.

The time of the last push is the date of the last commit. That is when the
commit was made, which can be earlier than the push.

A pull request is stacked when it targets another pull request's branch, or
when its description says "stacked on #N", "depends on #N", "blocked by #N",
"builds on #N" or "requires #N".

Some checks fail on most pull requests for reasons the author does not
control. They are listed as advisory in `build.py` (`ADVISORY_CHECKS`). The
page shows them but they never hold a pull request back. When GitHub reports a
failure but none of the checks the script reads failed, the page says a check
failed that is not listed.

## How reviewers are suggested

Only maintainers from `MAINTAINERS.md` are suggested, and only those with a
commit in the last 120 days or a review on a recently merged pull request.
They rank higher when they:

- committed to the changed files in the last 12 months,
- reviewed recent changes to the same files,
- filed the issue the pull request fixes.

Reviewers who already have many pull requests waiting on them rank lower.
Nobody is asked for a review automatically.

## Tests

```bash
make review-queue-test
```

The cases are real pull requests recorded on 2026-12-08 in
`testdata/pulls.json`.

## Publishing

`.github/workflows/review-queue.yml` runs the tests and builds the page on
every pull request that changes it. The built page is attached to the run as
the `review-queue-page` artifact.

The published page is public. It names people next to how long a pull request
has waited on them, so the maintainers should agree before it is turned on.
The page asks search engines not to index it.

Publishing stays off, and the scheduled runs do nothing, until two settings are
made:

1. Settings, Pages, Source: **GitHub Actions**.
2. Settings, Secrets and variables, Actions, Variables: `REVIEW_QUEUE_PUBLISH`
   set to `true`.

Once on, the page is rebuilt every hour at 17 minutes past and published at
`/review-queue/`.

To turn it off, remove the variable, then set Settings, Pages, Source back to
**Deploy from a branch** with `gh-pages` and `/ (root)`. Removing only the
variable stops chart updates too, and leaves the last page up.

Pages serves one site per repository, so the published site also carries the
Helm chart repository from the `gh-pages` branch at `/charts/`. That is the
address `charts/README.md` gives for `helm repo add`. The workflow also runs
after every Release run, so a new chart is served within minutes. If the page
cannot be built, the charts are still published with the last published page.
