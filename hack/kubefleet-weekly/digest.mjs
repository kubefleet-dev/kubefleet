import { appendFile, readFile, writeFile } from 'node:fs/promises';
import { pathToFileURL } from 'node:url';

const REPOSITORY = 'kubefleet-dev/kubefleet';
const FIELDS = 'number title url updatedAt author { login }';
const ISSUES = `query($owner:String!, $name:String!, $after:String) {
  repository(owner:$owner, name:$name) {
    issues(first:100, after:$after, states:OPEN, orderBy:{field:UPDATED_AT,direction:ASC}) {
      nodes { ${FIELDS} assignees(first:5) { totalCount nodes { login } } }
      pageInfo { hasNextPage endCursor }
    }
  }
}`;
const PULL_REQUESTS = `query($owner:String!, $name:String!, $after:String) {
  repository(owner:$owner, name:$name) {
    pullRequests(first:100, after:$after, states:OPEN, orderBy:{field:UPDATED_AT,direction:ASC}) {
      nodes {
        ${FIELDS} isDraft reviewDecision headRefOid
        reviewRequests(first:5) {
          totalCount nodes { requestedReviewer { ... on User { login } ... on Team { slug } } }
        }
      }
      pageInfo { hasNextPage endCursor }
    }
  }
}`;
const REVIEWS = `query($owner:String!, $name:String!, $number:Int!, $after:String) {
  repository(owner:$owner, name:$name) {
    pullRequest(number:$number) {
      latestOpinionatedReviews(first:100, after:$after) {
        nodes { state author { login __typename } commit { oid } }
        pageInfo { hasNextPage endCursor }
      }
    }
  }
}`;

function historyQuery(pullRequest, single = false) {
  const field = pullRequest ? 'pullRequests' : 'issues';
  const states = pullRequest ? 'OPEN,CLOSED,MERGED' : 'OPEN,CLOSED';
  const timeline = `timelineItems(first:100, after:${single ? '$after' : 'null'}, since:$since,
    itemTypes:[CLOSED_EVENT,REOPENED_EVENT${pullRequest ? ',MERGED_EVENT' : ''}]) {
      nodes {
        __typename
        ... on ClosedEvent { createdAt }
        ... on ReopenedEvent { createdAt }
        ${pullRequest ? '... on MergedEvent { createdAt }' : ''}
      }
      pageInfo { hasNextPage endCursor }
    }`;
  return `query($owner:String!, $name:String!, $after:String, $since:DateTime!${single ? ', $number:Int!' : ''}) {
    repository(owner:$owner, name:$name) {
      ${single
        ? `${pullRequest ? 'pullRequest' : 'issue'}(number:$number) { ${timeline} }`
        : `${field}(first:100, after:$after, states:[${states}], orderBy:{field:UPDATED_AT,direction:DESC}) {
            nodes { number createdAt updatedAt state ${timeline} }
            pageInfo { hasNextPage endCursor }
          }`}
    }
  }`;
}

export async function githubQuery(query, variables, token, fetcher = fetch) {
  if (!token) throw new Error('GH_TOKEN is required to collect GitHub data.');
  let response;
  try {
    response = await fetcher('https://api.github.com/graphql', {
      method: 'POST',
      headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
      body: JSON.stringify({ query, variables }),
      signal: AbortSignal.timeout(30_000),
      redirect: 'error',
    });
  } catch {
    throw new Error('GitHub request failed; collection is incomplete. Nothing was posted.');
  }
  if (!response.ok) throw new Error(`GitHub returned HTTP ${response.status}; nothing was posted.`);
  const result = await response.json();
  if (result.errors?.length || !result.data?.repository) {
    throw new Error('GitHub returned errors or an inaccessible repository; nothing was posted.');
  }
  return result.data.repository;
}

function validateConnection(connection) {
  if (!Array.isArray(connection?.nodes) || connection.nodes.some(node => !node)
      || typeof connection.pageInfo?.hasNextPage !== 'boolean') {
    throw new Error('Incomplete GitHub connection; nothing was posted.');
  }
}

async function paginate(query, variables, select, request, stop = () => false) {
  const nodes = [];
  const cursors = new Set();
  let after = null;
  do {
    const connection = select(await request(query, { ...variables, after }));
    validateConnection(connection);
    const stopIndex = connection.nodes.findIndex(stop);
    nodes.push(...(stopIndex < 0 ? connection.nodes : connection.nodes.slice(0, stopIndex)));
    if (stopIndex >= 0) break;
    if (!connection.pageInfo.hasNextPage) break;
    after = connection.pageInfo.endCursor;
    if (!after || cursors.has(after)) {
      throw new Error('GitHub pagination did not advance; nothing was posted.');
    }
    cursors.add(after);
  } while (true);
  return nodes;
}

function openAt(item, events, time) {
  if (Date.parse(item.createdAt) > time) return 0;
  const next = events.find(event => Date.parse(event.createdAt) > time);
  if (next) return next.__typename === 'ReopenedEvent' ? 0 : 1;
  if (events.length) return events.at(-1).__typename === 'ReopenedEvent' ? 1 : 0;
  return item.state === 'OPEN' ? 1 : 0;
}

export async function collectChanges(request, now) {
  const until = now.getTime();
  const since = new Date(until - 7 * 24 * 60 * 60 * 1000).toISOString();
  const [owner, name] = REPOSITORY.split('/');
  const variables = { owner, name, since };
  const changes = {};
  for (const pullRequest of [false, true]) {
    const field = pullRequest ? 'pullRequests' : 'issues';
    const items = await paginate(historyQuery(pullRequest), variables, repo => repo[field], request,
      item => Date.parse(item.updatedAt) < Date.parse(since));
    let change = 0;
    for (const item of items) {
      if (!Number.isSafeInteger(item.number) || !Number.isFinite(Date.parse(item.createdAt))
          || !Number.isFinite(Date.parse(item.updatedAt))
          || !['OPEN', 'CLOSED', ...(pullRequest ? ['MERGED'] : [])].includes(item.state)) {
        throw new Error('Invalid GitHub history; nothing was posted.');
      }
      validateConnection(item.timelineItems);
      const events = item.timelineItems.pageInfo.hasNextPage
        ? await paginate(historyQuery(pullRequest, true), { ...variables, number: item.number },
          repo => repo[pullRequest ? 'pullRequest' : 'issue']?.timelineItems, request)
        : item.timelineItems.nodes;
      if (events.some(event => !Number.isFinite(Date.parse(event.createdAt))
          || !['ClosedEvent', 'ReopenedEvent', ...(pullRequest ? ['MergedEvent'] : [])].includes(event.__typename))) {
        throw new Error('Invalid GitHub state transition; nothing was posted.');
      }
      events.sort((a, b) => a.createdAt.localeCompare(b.createdAt));
      // Reconstruct states instead of counting events: a merge may also emit a
      // close event, and close/reopen cycles must not inflate the net change.
      change += openAt(item, events, until) - openAt(item, events, Date.parse(since));
    }
    changes[field] = change;
  }
  return { since, until: now.toISOString(), ...changes };
}

function validateCount(connection) {
  if (!Number.isInteger(connection?.totalCount) || connection.totalCount < 0
      || !Array.isArray(connection.nodes)
      || connection.nodes.length !== Math.min(connection.totalCount, 5)
      || connection.nodes.some(node => !node)) {
    throw new Error('Incomplete GitHub assignment/reviewer data; nothing was posted.');
  }
}

export function classifyPullRequest(pr, reviews = []) {
  if (pr.isDraft) return null;
  if (pr.reviewRequests.totalCount > 0) return 'review';
  switch (pr.reviewDecision) {
    case 'APPROVED': return 'approved';
    case 'REVIEW_REQUIRED': return 'review';
    case 'CHANGES_REQUESTED': return null;
    case null: break;
    default: throw new Error(`Unknown review decision for PR #${pr.number}; nothing was posted.`);
  }
  // Without a required-review policy GitHub returns null, not REVIEW_REQUIRED.
  const opinions = reviews.filter(review => review.author?.__typename === 'User'
    && review.author.login !== pr.author?.login);
  if (opinions.some(review => review.state === 'CHANGES_REQUESTED')) return null;
  return opinions.some(review => review.state === 'APPROVED' && review.commit?.oid === pr.headRefOid)
    ? 'approved' : 'review';
}

export async function collectDigest(request, now = new Date()) {
  const [owner, name] = REPOSITORY.split('/');
  const variables = { owner, name };
  const issues = await paginate(ISSUES, variables, repo => repo.issues, request);
  const prs = await paginate(PULL_REQUESTS, variables, repo => repo.pullRequests, request);
  const sections = { assigned: [], review: [], approved: [] };
  for (const issue of issues) {
    validateCount(issue.assignees);
    if (issue.assignees.totalCount > 0) sections.assigned.push(issue);
  }
  for (const pr of prs) {
    validateCount(pr.reviewRequests);
    const reviews = !pr.isDraft && pr.reviewDecision === null && pr.reviewRequests.totalCount === 0
      ? await paginate(REVIEWS, { ...variables, number: pr.number },
        repo => repo.pullRequest?.latestOpinionatedReviews, request) : [];
    const section = classifyPullRequest(pr, reviews);
    if (section) sections[section].push(pr);
  }
  for (const items of Object.values(sections)) {
    items.sort((a, b) => a.updatedAt.localeCompare(b.updatedAt) || a.number - b.number);
  }
  const changes = await collectChanges(request, now);
  return {
    generatedAt: now.toISOString(),
    totals: { issues: issues.length, pullRequests: prs.length },
    changes,
    sections,
  };
}

function escapeSlack(value) {
  return value.replace(/[&<>]/g, char => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;' })[char]);
}

function plain(value, limit = 180) {
  return escapeSlack(String(value).replace(/[\r\n\t]+/g, ' ')
    .replace(/[*_~`|]/g, '').slice(0, limit));
}

function shortDate(value, time = false) {
  return new Intl.DateTimeFormat('en-US', {
    month: 'short', day: 'numeric', timeZone: 'UTC',
    ...(time ? { year: 'numeric', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' } : {}),
  }).format(new Date(value));
}

const markdown = text => ({ type: 'mrkdwn', text, verbatim: true });

function itemLine(item, assigned) {
  if (!Number.isSafeInteger(item.number) || item.number <= 0
      || item.url !== `https://github.com/${REPOSITORY}/${assigned ? 'issues' : 'pull'}/${item.number}`
      || typeof item.title !== 'string' || !Number.isFinite(Date.parse(item.updatedAt))) {
    throw new Error('Invalid GitHub item; nothing was posted.');
  }
  const connection = assigned ? item.assignees : item.reviewRequests;
  const people = assigned
    ? connection.nodes.map(node => node.login)
    : connection.nodes.map(node => node.requestedReviewer?.login ?? node.requestedReviewer?.slug ?? 'reviewer');
  const extra = connection.totalCount - people.length;
  const names = people.map(person => plain(person, 40)).join(', ');
  const details = assigned
    ? `Assigned: ${names}${extra > 0 ? ` (+${extra} more)` : ''}`
    : `Author: ${plain(item.author?.login ?? 'deleted user', 40)}${names ? `; requested: ${names}` : ''}${extra > 0 ? ` (+${extra} more)` : ''}`;
  return `*<${item.url}|#${item.number} ${plain(item.title)}>*\n_${details} \u00b7 Updated ${shortDate(item.updatedAt)}_`;
}

export function renderDigest(digest) {
  const { totals, changes } = digest;
  if (!Number.isFinite(Date.parse(changes?.since)) || !Number.isFinite(Date.parse(changes?.until))
      || ['issues', 'pullRequests'].some(key => !Number.isSafeInteger(totals?.[key])
        || !Number.isSafeInteger(changes?.[key]) || totals[key] < 0 || totals[key] - changes[key] < 0)) {
    throw new Error('Incomplete or inconsistent GitHub overview; nothing was posted.');
  }
  const delta = value => value > 0 ? `+${value}` : String(value);
  const trend = value => `${value > 0 ? '\u2191' : value < 0 ? '\u2193' : '\u2194'} ${delta(value)} in the last 7 days`;
  const sections = [
    ['assigned', '\uD83D\uDCCB Assigned issues needing attention', 'is:issue is:open -no:assignee'],
    ['review', '\uD83D\uDC40 PRs needing review', 'is:pr is:open draft:false'],
    ['approved', '\u2705 Approved PRs awaiting maintainer action', 'is:pr is:open draft:false'],
  ];
  const blocks = [
    { type: 'header', text: { type: 'plain_text', text: 'KubeFleet Weekly', emoji: false } },
    { type: 'context', elements: [markdown(`<https://github.com/${REPOSITORY}|${REPOSITORY}> \u00b7 Weekly maintainer digest\n${shortDate(changes.since, true)} - ${shortDate(changes.until, true)} UTC`)] },
    {
      type: 'section',
      text: markdown('*This week at a glance*'),
      fields: [
        markdown(`*Open issues*\n*${totals.issues}*\n${trend(changes.issues)}`),
        markdown(`*Open PRs*\n*${totals.pullRequests}*\n${trend(changes.pullRequests)}`),
        markdown(`*Awaiting review*\n*${digest.sections.review.length}*\nNon-draft PRs`),
        markdown(`*Approved PRs*\n*${digest.sections.approved.length}*\nAwaiting maintainer action`),
      ],
    },
    { type: 'divider' },
  ];
  for (const [key, title, query] of sections) {
    const items = digest.sections[key];
    // Keep grouped rows comfortably below Slack's 3,000-character section limit.
    const lines = [];
    let length = 0;
    for (const item of items) {
      const line = itemLine(item, key === 'assigned');
      if (lines.length === 5 || length + line.length + 2 > 2_400) break;
      lines.push(line);
      length += line.length + 2;
    }
    // The full PR list is deliberately broader: GitHub search does not reproduce
    // the conservative review fallback used when no review policy is configured.
    const url = `https://github.com/${REPOSITORY}/${key === 'assigned' ? 'issues' : 'pulls'}?q=${encodeURIComponent(`${query} sort:updated-asc`)}`;
    const omitted = items.length - lines.length;
    const footer = `${omitted ? `${omitted} more not shown. ` : ''}<${url}|Browse ${key === 'assigned' ? 'assigned issues' : 'all non-draft open PRs'}>`;
    blocks.push(
      { type: 'section', text: markdown(`*${title} (${items.length})*`) },
      { type: 'section', text: markdown(lines.join('\n\n') || '_Nothing to highlight._') },
      { type: 'context', elements: [markdown(footer)] },
      { type: 'divider' },
    );
  }
  blocks.push(
    { type: 'section', text: markdown(`*<https://github.com/${REPOSITORY}/issues?q=${encodeURIComponent('is:issue is:open')}|Open issues>* \u00b7 *<https://github.com/${REPOSITORY}/pulls?q=${encodeURIComponent('is:pr is:open')}|Open pull requests>*`) },
    { type: 'context', elements: [markdown('Oldest activity first \u00b7 Up to 5 items per section \u00b7 Totals include unassigned issues and draft PRs')] },
    { type: 'context', elements: [markdown('Net changes use creation/close/reopen/merge history; deletions and transfers are not tracked. Approval is not proof of passing checks or mergeability.')] },
  );
  return {
    text: `KubeFleet Weekly: ${totals.issues} open issues (${delta(changes.issues)}), ${totals.pullRequests} open PRs (${delta(changes.pullRequests)}) over the last 7 days. ${digest.sections.assigned.length} assigned issues, ${digest.sections.review.length} PRs needing review, ${digest.sections.approved.length} approved PRs.`,
    blocks,
    unfurl_links: false,
    unfurl_media: false,
  };
}

export async function postToSlack(payload, webhook, fetcher = fetch) {
  if (!webhook) throw new Error('KUBEFLEET_SLACK_WEBHOOK_URL is required; nothing was posted.');
  let url;
  try {
    url = new URL(webhook);
  } catch {
    throw new Error('Invalid Slack webhook URL; nothing was posted.');
  }
  if (url.protocol !== 'https:' || url.hostname !== 'hooks.slack.com'
      || url.port || url.username || url.password || url.search || url.hash
      || !/^\/services\/[^/]+\/[^/]+\/[^/]+$/.test(url.pathname)) {
    throw new Error('Expected a hooks.slack.com incoming webhook; nothing was posted.');
  }
  let response;
  let body;
  try {
    response = await fetcher(url.href, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
      signal: AbortSignal.timeout(30_000),
      redirect: 'error',
    });
    body = await response.text();
  } catch {
    // Fetch errors can include the secret URL, so never log their raw contents.
    throw new Error('Slack delivery outcome is unknown. Check #kubefleet before retrying.');
  }
  if (!response.ok || body !== 'ok') {
    throw new Error(`Slack did not confirm delivery (HTTP ${response.status}). Check #kubefleet before retrying.`);
  }
}

export async function main(args, env = process.env, fetcher = fetch) {
  const [command, file, ...extra] = args;
  if (!file || extra.length || !['collect', 'post'].includes(command)) {
    throw new Error('Usage: node digest.mjs collect|post <payload.json>. collect never posts.');
  }
  if (command === 'collect') {
    const digest = await collectDigest((query, variables) =>
      githubQuery(query, variables, env.GH_TOKEN, fetcher));
    const payload = renderDigest(digest);
    await writeFile(file, `${JSON.stringify(payload, null, 2)}\n`);
    if (env.GITHUB_STEP_SUMMARY) {
      // HTML escaping keeps issue titles from injecting summary markup.
      const preview = JSON.stringify(payload, null, 2)
        .replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;');
      await appendFile(env.GITHUB_STEP_SUMMARY, `## KubeFleet Weekly dry-run preview\n\n<pre>${preview}</pre>\n`);
    }
    console.log(payload.text);
  } else {
    const payload = JSON.parse(await readFile(file, 'utf8'));
    await postToSlack(payload, env.KUBEFLEET_SLACK_WEBHOOK_URL, fetcher);
    console.log('Slack confirmed delivery to the webhook-configured channel.');
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  main(process.argv.slice(2)).catch(error => {
    console.error(error.message);
    process.exitCode = 1;
  });
}

