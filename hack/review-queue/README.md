# Review queue

A page that lists the open pull requests and shows who each one is waiting on.
It also suggests reviewers for the pull requests that have none, and draws
stacked pull requests as a ladder.

Nothing here changes GitHub. The page only reads.

## Run it locally

You need Python 3 and the `gh` CLI, logged in.

```bash
python3 hack/review-queue/build.py
open hack/review-queue/index.html
```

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
| Changes were requested and nothing was pushed since | The author |
| Changes were requested and new commits came after | The reviewer |
| A review thread has a reply from a reviewer last | The author |
| A review thread has a reply from the author last | The reviewer |
| It is approved | Any maintainer, to merge |
| A reviewer is requested by name | That reviewer |
| A reviewer commented and nothing was pushed since | The author |
| A reviewer commented and new commits came after | The reviewer |
| Nobody is requested by name | Nobody, so reviewers are suggested |

A pull request is stacked when it targets another pull request's branch, or
when its description says "stacked on #N", "depends on #N", "blocked by #N",
"builds on #N" or "requires #N".

Some checks fail on most pull requests for reasons the author does not
control. They are listed as advisory in `build.py` (`ADVISORY_CHECKS`). The
page shows them but they never hold a pull request back.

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
python3 -m unittest discover -s hack/review-queue -v
```

The cases are real pull requests recorded on 2026-12-08 in
`testdata/pulls.json`.

## Publishing

`.github/workflows/review-queue.yml` runs the tests and builds the page on
every pull request that changes it. The built page is attached to the run as
the `review-queue-page` artifact.

On weekdays it also rebuilds the page every hour and publishes it to GitHub
Pages at `/review-queue/`. Publishing stays off until two settings are made:

1. Settings, Pages, Source: **GitHub Actions**.
2. Settings, Secrets and variables, Actions, Variables: `REVIEW_QUEUE_PUBLISH`
   set to `true`.

Pages serves one site per repository, so the published site also carries the
Helm chart repository from the `gh-pages` branch at `/charts/`. That is the
address `charts/README.md` gives for `helm repo add`.
