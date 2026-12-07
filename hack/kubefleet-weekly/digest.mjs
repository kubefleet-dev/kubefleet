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

async function paginate(query, variables, select, request) {
  const nodes = [];
  const cursors = new Set();
  let after = null;
  do {
    const connection = select(await request(query, { ...variables, after }));
    if (!Array.isArray(connection?.nodes) || connection.nodes.some(node => !node)
        || typeof connection.pageInfo?.hasNextPage !== 'boolean') {
      throw new Error('Incomplete GitHub connection; nothing was posted.');
    }
    nodes.push(...connection.nodes);
    if (!connection.pageInfo.hasNextPage) break;
    after = connection.pageInfo.endCursor;
    if (!after || cursors.has(after)) {
      throw new Error('GitHub pagination did not advance; nothing was posted.');
    }
    cursors.add(after);
  } while (true);
  return nodes;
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
  return { generatedAt: now.toISOString(), sections };
}

function escapeSlack(value) {
  return value.replace(/[&<>]/g, char => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;' })[char]);
}

function plain(value, limit = 180) {
  return escapeSlack(String(value).replace(/[\r\n\t]+/g, ' ')
    .replace(/[*_~`|]/g, '').slice(0, limit));
}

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
  return `- <${item.url}|#${item.number}> ${plain(item.title)}\n  ${details}; updated ${item.updatedAt.slice(0, 10)}`;
}

export function renderDigest(digest) {
  const sections = [
    ['assigned', 'Assigned issues needing attention', 'is:issue is:open -no:assignee'],
    ['review', 'PRs needing review', 'is:pr is:open draft:false'],
    ['approved', 'Approved PRs awaiting maintainer action', 'is:pr is:open draft:false'],
  ];
  const blocks = [
    { type: 'header', text: { type: 'plain_text', text: 'KubeFleet Weekly', emoji: false } },
    { type: 'section', text: { type: 'mrkdwn', text: `Outstanding work in <https://github.com/${REPOSITORY}|${REPOSITORY}> as of ${digest.generatedAt.slice(0, 10)} (UTC).`, verbatim: true } },
  ];
  for (const [key, title, query] of sections) {
    const items = digest.sections[key];
    // Keep every section below Slack's 3,000-character limit, including its footer.
    const lines = [];
    let length = 0;
    for (const item of items) {
      const line = itemLine(item, key === 'assigned');
      if (lines.length === 5 || length + line.length + 1 > 2_400) break;
      lines.push(line);
      length += line.length + 1;
    }
    // The full PR list is deliberately broader: GitHub search does not reproduce
    // the conservative review fallback used when no review policy is configured.
    const url = `https://github.com/${REPOSITORY}/${key === 'assigned' ? 'issues' : 'pulls'}?q=${encodeURIComponent(query)}`;
    const omitted = items.length - lines.length;
    const footer = `${omitted ? `${omitted} more not shown. ` : ''}<${url}|Browse ${key === 'assigned' ? 'assigned issues' : 'all non-draft open PRs'}>`;
    const text = `*${title} (${items.length})*\n${lines.join('\n') || 'None.'}\n${footer}`;
    blocks.push({ type: 'section', text: { type: 'mrkdwn', text, verbatim: true } });
  }
  blocks.push({
    type: 'context',
    elements: [{ type: 'mrkdwn', text: 'Oldest activity first; up to 5 items per section. Approval is not proof of passing checks or mergeability. Maintainers decide whether to merge or close.', verbatim: true }],
  });
  return {
    text: `KubeFleet Weekly: ${digest.sections.assigned.length} assigned issues, ${digest.sections.review.length} PRs needing review, ${digest.sections.approved.length} approved PRs.`,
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

