# KubeFleet Weekly

A read-only GitHub digest posted to CNCF Slack **#kubefleet** (channel
`C08KR7589R8`) every **Monday at 08:00 Australia/Sydney**. Native GitHub Actions
timezone scheduling accounts for daylight saving; runs can be delayed by GitHub.
No Microsoft-internal services, AI model, npm dependencies, or running bot server
are required.

## What is reported

The digest is a snapshot of outstanding work, not only activity from the past week.

An **Overview** at the top shows the totals for all open issues (assigned and
unassigned) and all open PRs (including drafts), followed by their signed net
changes over the preceding **seven days**. For example, `125 (+5)` means a net
increase of five open items from recorded state changes, not five newly created items.
The UTC comparison window is shown in the header, with times displayed to the minute.

The message uses native Slack Block Kit: a two-column dashboard with four
headline metrics, directional seven-day changes, section icons and dividers,
bold linked item titles, quieter italic metadata, and GitHub navigation links.
Navigation uses ordinary links rather than interactive buttons, keeping the
digest webhook-only without an interaction acknowledgement service.
Slack controls fonts, colors, and mobile reflow, so the layout is not a
pixel-for-pixel reproduction of a Teams Adaptive Card.

Changes are reconstructed from creation times and fully paginated close,
reopen, and merge history. An item opened and closed during the window has zero
net effect; reopening an older item increases the count, and merging an older
open PR decreases it. No previous delivery or stored baseline is required, so
the first report can include changes. Missing/failed history stops collection
rather than displaying a fabricated zero. Permanently deleted and transferred
items are not accounted for: the current repository API cannot reconstruct all
such historical membership changes. This limitation is shown in the overview.
GitHub API collection is not an atomic snapshot, so counts can also be affected
by concurrent repository activity.

| Section | Inclusion rule |
| --- | --- |
| Assigned issues needing attention | All open issues with at least one assignee. No inactivity threshold. |
| PRs needing review | Open, non-draft PRs with pending review requests or GitHub's `REVIEW_REQUIRED` decision. |
| Approved PRs awaiting maintainer action | Open, non-draft PRs with GitHub's `APPROVED` decision and no pending review requests. |

For repositories/branches without required-review policies, GitHub can return no
review decision. In that case, pending requests take priority. Otherwise, the
latest opinionated review per reviewer is used: any human changes-requested
review keeps the PR out of the digest; a human approval on the current head puts
it in the approved section; absent such approval it needs review. Author, bot,
deleted-user, dismissed, and previous-head approvals do not establish approval.
Re-requested reviews go in the review section, including after changes requested.
Drafts are excluded throughout.

Each section shows its total and up to five items, oldest activity first, with
links and last-activity dates in UTC. Assignees/requested reviewers are limited
to five displayed names per item, with an explicit remaining count. Long titles
are shortened, and Slack section limits may reduce the number of displayed
items further. Overflow is counted, with a link to browse GitHub. PR browse links
intentionally include all non-draft open PRs: GitHub search does not exactly
reproduce the no-policy fallback. Titles are escaped and automatic mention
parsing and link unfurls are disabled.

**Approved does not mean safe to merge.** Checks, conflicts, permissions, and
maintainer judgment still apply. The workflow never assigns, comments, requests
reviews, merges, closes, or edits GitHub items.

## Setup and activation

1. Review and merge the workflow/helper into the repository's default branch.
   Scheduled delivery is disabled until explicitly enabled.
2. A Slack app owner creates **KubeFleet Weekly** in the CNCF workspace and enables
   **Incoming Webhooks**. Obtain workspace administrator approval if required.
   Authorize a webhook specifically for **#kubefleet**. No Slack message-history
   access, events, or `chat:write` permission is needed.
3. A repository administrator adds the webhook as repository Actions secret
   `KUBEFLEET_SLACK_WEBHOOK_URL` under **Settings > Secrets and variables >
   Actions > Secrets**. Treat the URL as a password; never include it in chat,
   issues, code, or logs. The webhook configuration determines the destination;
   the code cannot override it with a channel ID.
4. Under **Actions > Variables**, add repository variable
   `KUBEFLEET_WEEKLY_ENABLED` with value `false`. Missing/false disables scheduled
   collection and posting. Ensure organization policy permits Actions and the
   workflow's read-only `contents`, `issues`, and `pull-requests` permissions.
   The workflow uses the built-in short-lived GitHub token, not a PAT.
5. From **Actions > KubeFleet Weekly > Run workflow**, select the default branch
   and leave **Preview only** checked. Inspect the JSON payload in the run's job
   summary and compare the reported items/counts against GitHub. A preview never
   accesses the Slack secret or posts a message.
6. After the channel owner approves a live test, manually run from the default
   branch with **Preview only** unchecked. Confirm exactly one correctly
   formatted message in #kubefleet. Manual delivery works while the enable
   variable is false so rollout can be tested before scheduling is enabled.
7. Set `KUBEFLEET_WEEKLY_ENABLED` to `true` and check the first scheduled run.
   Assign a maintainer to monitor workflow failures and manage credentials.

Live delivery is restricted to the default branch. Manual dry-runs can use
another branch to preview changes. The workflow skips forks/other repositories
entirely so a fork does not accidentally post into the upstream channel.

## Local preview and tests

Use Node.js 24 or newer. From the repository root in PowerShell, with GitHub CLI
already authenticated to read this public repository:

```powershell
node --test hack\kubefleet-weekly\digest.test.mjs
$env:GH_TOKEN = gh auth token
try {
    node hack\kubefleet-weekly\digest.mjs collect "$env:TEMP\kubefleet-weekly.json"
    Get-Content "$env:TEMP\kubefleet-weekly.json"
} finally {
    Remove-Item Env:\GH_TOKEN -ErrorAction SilentlyContinue
}
```

`collect` paginates issues, PRs, fallback reviews, and recent state-transition
history, stopping history collection when updates precede the comparison window.
Partial GraphQL responses,
missing connections, failed pages, and API errors fail collection instead of
posting an empty or partial backlog. No Slack credentials are needed for a
preview. The JSON file contains public GitHub information only.

The workflow runs collection and delivery in separate steps. Only the delivery
step receives the Slack secret. `post <payload.json>` is an explicit live
operation, not a preview; prefer the manual workflow for approved live tests.
Collection never invokes it automatically.

## PR check summary preview

The existing Workflow Lint workflow runs the Node.js tests on helper/workflow
changes as well as actionlint and the existing release-script checks. Its
**KubeFleet Weekly tests** job also writes a readable sample digest to the run's
summary. From a PR, open that check's **Details**, then the workflow run's
**Summary** to see the sample.

The sample uses fixed, fictional issues, PRs, and usernames passed through the
same production Slack formatter, including section counts, truncation, and
overflow links. Its overview includes illustrative positive and negative
seven-day changes. It does not collect live data, require credentials, or post to
Slack, and works for fork PRs with the existing read-only workflow permissions.
The preview preserves the metric grid, separators, emphasized titles, and
navigation links. GitHub approximates the Slack layout; fonts
and spacing are not pixel-identical.
Manual collection still provides the real JSON payload in its Actions summary.

To print the readable sample locally without authentication:

```powershell
node hack\kubefleet-weekly\sample-preview.mjs
```

In Actions it appends to `GITHUB_STEP_SUMMARY`; locally it prints to standard
output unless that environment variable is set.

## Failures and disabling

- Inspect failed runs in GitHub Actions. Missing credentials and failed API
  requests fail explicitly; unavailable data is not reported as an empty week.
- Delivery is a single HTTP request with a timeout, without redirects or
  automatic retries. A timeout, network failure, unexpected response, or failed
  job after posting may leave delivery uncertain. **Check #kubefleet before
  rerunning.** Webhooks do not provide exactly-once delivery or deletion.
- Workflow concurrency prevents overlapping runs, not duplicates from a later
  manual rerun. Check the channel before every manual live run.
- Setting `KUBEFLEET_WEEKLY_ENABLED` to `false` stops future scheduled jobs.
  It does not stop an already running job or disable explicit manual delivery;
  cancel active runs as appropriate. Disable the workflow in Actions to stop
  both scheduled and manual workflow execution.
- Revoke an exposed webhook in Slack and replace the GitHub secret. Never log
  the old or replacement URL. No history-reading permission is requested, so
  the workflow cannot inspect Slack to confirm previous messages.

