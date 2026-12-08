import assert from 'node:assert/strict';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { execFileSync } from 'node:child_process';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import test from 'node:test';
import { classifyPullRequest, collectChanges, collectDigest, githubQuery, main, postToSlack, renderDigest } from './digest.mjs';
import { renderSamplePreview } from './sample-preview.mjs';

const now = new Date('2026-12-07T00:00:00Z');
const count = nodes => ({ totalCount: nodes.length, nodes });
const page = (nodes, endCursor = null) => ({
  nodes, pageInfo: { hasNextPage: endCursor !== null, endCursor },
});
const issue = (number, overrides = {}) => ({
  number, title: `Issue ${number}`, url: `https://github.com/kubefleet-dev/kubefleet/issues/${number}`,
  updatedAt: '2026-12-01T00:00:00Z', author: { login: 'author' },
  assignees: count([{ login: 'maintainer' }]), ...overrides,
});
const pr = (number, overrides = {}) => ({
  ...issue(number), url: `https://github.com/kubefleet-dev/kubefleet/pull/${number}`,
  isDraft: false, headRefOid: 'head', reviewDecision: 'REVIEW_REQUIRED',
  reviewRequests: count([]), ...overrides,
});
const opinion = (state, overrides = {}) => ({
  state, author: { login: 'reviewer', __typename: 'User' }, commit: { oid: 'head' }, ...overrides,
});
const digest = (sections = {}) => ({
  generatedAt: now.toISOString(),
  totals: { issues: 125, pullRequests: 32 },
  changes: {
    issues: 5, pullRequests: -3,
    since: '2026-11-30T00:00:00.000Z', until: now.toISOString(),
  },
  sections: { assigned: [], review: [], approved: [], ...sections },
});
const response = (body, status = 200) => new Response(body, { status });
const webhook = 'https://hooks.slack.com/services/TEST/TEST/not-a-real-secret';
const transition = (__typename, createdAt = '2026-12-02T00:00:00Z') => ({ __typename, createdAt });
const historicalItem = (overrides = {}) => ({
  number: 1, createdAt: '2026-01-01T00:00:00Z', updatedAt: '2026-12-03T00:00:00Z',
  state: 'OPEN', timelineItems: page([]), ...overrides,
});

test('seven-day changes reconstruct creation, closure, reopening, merges, and exact window boundaries', async () => {
  const cases = [
    [false, historicalItem({ createdAt: '2026-12-01T00:00:00Z' }), 1],
    [false, historicalItem({ createdAt: '2026-12-01T00:00:00Z', state: 'CLOSED', timelineItems: page([transition('ClosedEvent')]) }), 0],
    [false, historicalItem({ state: 'CLOSED', timelineItems: page([transition('ClosedEvent')]) }), -1],
    [false, historicalItem({ timelineItems: page([transition('ReopenedEvent')]) }), 1],
    [false, historicalItem({ timelineItems: page([transition('ClosedEvent', '2026-12-01T00:00:00Z'), transition('ReopenedEvent')]) }), 0],
    [false, historicalItem({ state: 'CLOSED' }), 0],
    [false, historicalItem({ createdAt: '2026-11-30T00:00:00Z' }), 0],
    [false, historicalItem({ state: 'CLOSED', timelineItems: page([transition('ClosedEvent', '2026-11-30T00:00:00Z')]) }), 0],
    [false, historicalItem({ state: 'CLOSED', timelineItems: page([transition('ClosedEvent', now.toISOString())]) }), -1],
    [false, historicalItem({ createdAt: '2026-12-08T00:00:00Z' }), 0],
    [false, historicalItem({ state: 'CLOSED', timelineItems: page([transition('ClosedEvent', '2026-12-08T00:00:00Z')]) }), 0],
    [false, historicalItem({ timelineItems: page([transition('ReopenedEvent', '2026-12-08T00:00:00Z')]) }), 0],
    [true, historicalItem({ state: 'MERGED', timelineItems: page([transition('MergedEvent')]) }), -1],
    [true, historicalItem({ state: 'MERGED', timelineItems: page([transition('MergedEvent'), transition('ClosedEvent')]) }), -1],
    [true, historicalItem({ state: 'MERGED', timelineItems: page([transition('ReopenedEvent', '2026-12-01T00:00:00Z'), transition('MergedEvent')]) }), 0],
    [true, historicalItem({ createdAt: '2026-12-01T00:00:00Z', state: 'MERGED', timelineItems: page([transition('MergedEvent')]) }), 0],
  ];
  for (const [isPr, item, want] of cases) {
    const result = await collectChanges(async (query, variables) => {
      assert.equal(variables.since, '2026-11-30T00:00:00.000Z');
      return query.includes('issues(')
        ? { issues: page(isPr ? [] : [item]) }
        : { pullRequests: page(isPr ? [item] : []) };
    }, now);
    assert.deepEqual(result, {
      since: '2026-11-30T00:00:00.000Z', until: now.toISOString(),
      issues: isPr ? 0 : want, pullRequests: isPr ? want : 0,
    }, JSON.stringify(item));
  }
});

test('history paginates changed items and long timelines, then stops at older updates', async () => {
  let issuePages = 0;
  let timelinePages = 0;
  const changes = await collectChanges(async (query, variables) => {
    if (query.includes('issues(')) {
      issuePages++;
      return { issues: variables.after
        ? page([historicalItem({ updatedAt: '2026-11-29T00:00:00Z' })], 'older-updates')
        : page([historicalItem({ timelineItems: page([transition('ClosedEvent')], 'more-events') })], 'more-items') };
    }
    if (query.includes('issue(number:')) {
      timelinePages++;
      return { issue: { timelineItems: variables.after
        ? page([transition('ReopenedEvent', '2026-12-03T00:00:00Z')])
        : page([transition('ClosedEvent')], 'more-events') } };
    }
    return { pullRequests: page([]) };
  }, now);
  assert.equal(changes.issues, 0);
  assert.equal(issuePages, 2);
  assert.equal(timelinePages, 2);
});

test('missing or malformed transition history fails instead of implying a zero change', async () => {
  for (const item of [
    historicalItem({ timelineItems: undefined }),
    historicalItem({ timelineItems: page([null]) }),
    historicalItem({ timelineItems: page([transition('UnknownEvent')]) }),
    historicalItem({ createdAt: 'invalid' }),
  ]) {
    await assert.rejects(collectChanges(async () => ({ issues: page([item]) }), now),
      /Incomplete|Invalid GitHub/);
  }
});

test('collects every issue/PR/review page, filters assigned issues and drafts, and sorts oldest first', async () => {
  const calls = [];
  const request = async (query, variables) => {
    calls.push(variables);
    if (query.includes('timelineItems(')) {
      return query.includes('issues(') ? { issues: page([]) } : { pullRequests: page([]) };
    }
    if (query.includes('issues(')) {
      return { issues: variables.after
        ? page([issue(1, { updatedAt: '2026-11-01T00:00:00Z' })])
        : page([issue(2), issue(3, { assignees: count([]) })], 'issues-next') };
    }
    if (query.includes('pullRequests(')) {
      return { pullRequests: variables.after
        ? page([pr(5, { reviewDecision: null }), pr(6, { isDraft: true, reviewDecision: null })])
        : page([pr(4)], 'prs-next') };
    }
    return { pullRequest: { latestOpinionatedReviews: variables.after
      ? page([opinion('APPROVED')]) : page([], 'reviews-next') } };
  };
  const result = await collectDigest(request, now);
  assert.deepEqual(result.sections.assigned.map(item => item.number), [1, 2]);
  assert.deepEqual(result.sections.review.map(item => item.number), [4]);
  assert.deepEqual(result.sections.approved.map(item => item.number), [5]);
  assert.equal(result.generatedAt, now.toISOString());
  assert.deepEqual(result.totals, { issues: 3, pullRequests: 3 });
  assert.deepEqual(calls.map(call => call.after), [null, 'issues-next', null, 'prs-next', null, 'reviews-next', null, null]);
});

test('rejects partial, null-node, and non-advancing connections instead of an empty report', async () => {
  for (const connection of [
    { nodes: [] },
    page([null]),
    { nodes: [], pageInfo: { hasNextPage: true, endCursor: null } },
    page([], 'repeated-cursor'),
  ]) {
    await assert.rejects(collectDigest(async () => ({ issues: connection })), /Incomplete|pagination/);
  }
});

test('rejects incomplete assignee and reviewer counts', async () => {
  for (const [issues, prs] of [
    [[issue(1, { assignees: { totalCount: 1, nodes: [] } })], []],
    [[], [pr(2, { reviewRequests: { totalCount: 1, nodes: [] } })]],
  ]) {
    await assert.rejects(collectDigest(async query => query.includes('issues(')
      ? { issues: page(issues) } : { pullRequests: page(prs) }), /Incomplete/);
  }
});

test('classifies current review decisions and explicit pending requests', () => {
  const requested = count([{ requestedReviewer: { login: 'reviewer' } }]);
  const cases = [
    [pr(1), [], 'review'],
    [pr(1, { reviewDecision: 'APPROVED' }), [], 'approved'],
    [pr(1, { reviewDecision: 'CHANGES_REQUESTED' }), [], null],
    [pr(1, { reviewDecision: 'CHANGES_REQUESTED', reviewRequests: requested }), [], 'review'],
    [pr(1, { reviewDecision: 'APPROVED', reviewRequests: requested }), [], 'review'],
    [pr(1, { isDraft: true, reviewDecision: 'APPROVED' }), [], null],
    [pr(1, { reviewDecision: null }), [], 'review'],
    [pr(1, { reviewDecision: null }), [opinion('APPROVED')], 'approved'],
    [pr(1, { reviewDecision: null }), [opinion('APPROVED', { commit: { oid: 'old-head' } })], 'review'],
    [pr(1, { reviewDecision: null }), [opinion('DISMISSED')], 'review'],
    [pr(1, { reviewDecision: null }), [opinion('APPROVED', { author: null })], 'review'],
    [pr(1, { reviewDecision: null }), [opinion('APPROVED', { author: { login: 'author', __typename: 'User' } })], 'review'],
    [pr(1, { reviewDecision: null }), [opinion('APPROVED', { author: { login: 'robot', __typename: 'Bot' } })], 'review'],
    [pr(1, { reviewDecision: null }), [opinion('APPROVED'), opinion('CHANGES_REQUESTED')], null],
    [pr(1, { reviewDecision: null, reviewRequests: requested }), [opinion('CHANGES_REQUESTED')], 'review'],
  ];
  for (const [item, reviews, want] of cases) {
    assert.equal(classifyPullRequest(item, reviews), want, JSON.stringify(item));
  }
  assert.throws(() => classifyPullRequest(pr(1, { reviewDecision: 'UNKNOWN' })), /Unknown review/);
});

test('renders counts, empty sections, pending reviewers and deleted authors', () => {
  const payload = renderDigest(digest({ review: [pr(1, {
    author: null,
    reviewRequests: count([{ requestedReviewer: { slug: 'maintainers' } }]),
  })] }));
  const rendered = JSON.stringify(payload);
  assert.match(rendered, /Assigned issues needing attention \(0\)/);
  assert.match(rendered, /None\./);
  assert.match(rendered, /Author: deleted user; requested: maintainers/);
  assert.match(rendered, /Approved PRs awaiting maintainer action \(0\)/);
  assert.match(payload.text, /1 PRs needing review/);
  assert.equal(payload.unfurl_links, false);
});

test('overview precedes details and displays signed changes without fabricating a baseline', () => {
  const payload = renderDigest(digest());
  assert.match(payload.blocks[2].text.text, /^\*Overview\*/);
  assert.match(payload.blocks[2].text.text, /Open issues: \*125\* \(\+5 over the last 7 days\)/);
  assert.match(payload.blocks[2].text.text, /Open PRs: \*32\* \(-3 over the last 7 days\)/);
  assert.match(payload.blocks[2].text.text, /Includes unassigned issues and draft PRs/);
  assert.match(payload.blocks[2].text.text, /deletions and transfers are not tracked/);
  assert.match(payload.blocks[3].text.text, /Assigned issues needing attention/);
  const unchanged = digest();
  unchanged.changes.issues = 0;
  assert.match(renderDigest(unchanged).blocks[2].text.text, /\(0 over the last 7 days\)/);
  assert.throws(() => renderDigest({ ...digest(), changes: undefined }), /Incomplete/);
});

test('escapes Slack injection, formatting and multi-line titles', () => {
  const payload = renderDigest(digest({ assigned: [issue(1, {
    title: '<!channel> <@U123> & *bold* _italic_ ~strike~ `code` | @here\nfake entry',
  })] }));
  const text = payload.blocks[3].text;
  assert.match(text.text, /&lt;!channel&gt; &lt;@U123&gt; &amp; bold italic strike code  @here fake entry/);
  assert.doesNotMatch(text.text, /<!channel>|<@U123>|\*bold\*|\\n/);
  assert.equal(text.verbatim, true);
});

test('bounds blocks and total payload, with accurate overflow and full-list links', () => {
  const many = Array.from({ length: 1_000 }, (_, i) => issue(i + 1, {
    title: '&'.repeat(500),
    assignees: { totalCount: 100, nodes: Array.from({ length: 5 }, () => ({ login: 'a'.repeat(39) })) },
  }));
  const payload = renderDigest(digest({
    assigned: many,
    review: many.map(item => pr(item.number, { title: item.title })),
    approved: [pr(1001, { reviewDecision: 'APPROVED' })],
  }));
  for (const block of payload.blocks.filter(block => block.type === 'section')) {
    assert.ok(block.text.text.length <= 3_000, `${block.text.text.length} exceeds Slack's section limit`);
  }
  assert.ok(JSON.stringify(payload).length < 40_000);
  const assignedText = payload.blocks[3].text.text;
  const shown = [...assignedText.matchAll(/\|#\d+>/g)].length;
  assert.match(assignedText, new RegExp(`${1000 - shown} more not shown`));
  assert.match(assignedText, /\(\+95 more\)/);
  assert.match(assignedText, /Browse assigned issues/);
  assert.match(assignedText, /is%3Aissue%20is%3Aopen%20-no%3Aassignee/);
  assert.match(payload.blocks[4].text.text, /Browse all non-draft open PRs/);
});

test('rejects invalid item URLs before they can become Slack links', () => {
  assert.throws(() => renderDigest(digest({ assigned: [issue(1, { url: 'https://example.com|injected' })] })), /Invalid GitHub item/);
});

test('GitHub collection rejects HTTP, GraphQL and network failures without leaking credentials', async () => {
  const token = 'test-token-never-log';
  let requests = 0;
  for (const fetcher of [
    async () => response('denied', 403),
    async () => response(JSON.stringify({ data: { repository: {} }, errors: [{ message: 'partial' }] })),
    async () => response(JSON.stringify({ data: { repository: null } })),
    async () => { throw new Error(token); },
  ]) {
    await assert.rejects(githubQuery('query', {}, token, async (...args) => {
      requests++;
      return fetcher(...args);
    }), error => !error.message.includes(token) && /GitHub/.test(error.message));
  }
  assert.equal(requests, 4);
  await assert.rejects(githubQuery('query', {}, '', () => { throw new Error('must not fetch'); }), /GH_TOKEN/);
});

test('collect is a no-Slack dry-run and produces an escaped Actions preview', async () => {
  const dir = await mkdtemp(path.join(tmpdir(), 'kubefleet-weekly-'));
  try {
    const file = path.join(dir, 'payload.json');
    const summary = path.join(dir, 'summary.md');
    const endpoints = [];
    const env = {
      GH_TOKEN: 'test', GITHUB_STEP_SUMMARY: summary,
      get KUBEFLEET_SLACK_WEBHOOK_URL() { throw new Error('collect must not access the Slack secret'); },
    };
    await main(['collect', file], env, async (url, options) => {
      endpoints.push(url);
      assert.equal(options.redirect, 'error');
      const { query } = JSON.parse(options.body);
      if (query.includes('timelineItems(')) {
        return response(JSON.stringify({ data: { repository: query.includes('issues(')
          ? { issues: page([]) } : { pullRequests: page([]) } } }));
      }
      return response(JSON.stringify({ data: { repository: query.includes('issues(')
        ? { issues: page([issue(1, { title: '</pre><script>bad</script>' })]) }
        : { pullRequests: page([]) } } }));
    });
    assert.deepEqual(endpoints, Array(4).fill('https://api.github.com/graphql'));
    assert.match(JSON.parse(await readFile(file, 'utf8')).text, /1 assigned issues/);
    const preview = await readFile(summary, 'utf8');
    assert.doesNotMatch(preview, /<script>/);
    assert.match(preview, /&amp;lt;/);
    assert.equal((preview.match(/<\/pre>/g) ?? []).length, 1);
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});

test('failed collection does not write a success payload or call Slack', async () => {
  const dir = await mkdtemp(path.join(tmpdir(), 'kubefleet-weekly-'));
  try {
    for (const failAt of [1, 2, 3, 4, 5]) {
      const file = path.join(dir, `payload-${failAt}.json`);
      let requests = 0;
      await assert.rejects(main(['collect', file], { GH_TOKEN: 'test' }, async (url, options) => {
        requests++;
        assert.equal(url, 'https://api.github.com/graphql');
        if (requests === failAt) return response('unavailable', 503);
        const { query } = JSON.parse(options.body);
        if (query.includes('timelineItems(')) {
          return response(JSON.stringify({ data: { repository: query.includes('issues(')
            ? { issues: page([]) } : { pullRequests: page([]) } } }));
        }
        return response(JSON.stringify({ data: { repository: query.includes('issues(')
          ? { issues: page([issue(requests)], requests === 1 ? 'next-issue-page' : null) }
          : { pullRequests: page([]) } } }));
      }), /HTTP 503/);
      assert.equal(requests, failAt);
      await assert.rejects(readFile(file), { code: 'ENOENT' });
    }
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});

test('requires a valid webhook before making a delivery request', async () => {
  for (const url of [undefined, 'not-a-url', 'http://hooks.slack.com/services/T/B/S',
    'https://example.com/services/T/B/S', `${webhook}?secret=bad`, `https://user@hooks.slack.com/services/T/B/S`]) {
    await assert.rejects(postToSlack({}, url, () => { throw new Error('must not fetch'); }),
      /required|Invalid Slack|Expected a hooks/);
  }
});

test('posts once, disables redirects, and requires Slack acknowledgement', async () => {
  const payload = renderDigest(digest());
  let requests = 0;
  await postToSlack(payload, webhook, async (url, options) => {
    requests++;
    assert.equal(url, webhook);
    assert.equal(options.method, 'POST');
    assert.equal(options.redirect, 'error');
    assert.deepEqual(JSON.parse(options.body), payload);
    return response('ok');
  });
  assert.equal(requests, 1);
});

test('never retries or leaks the webhook on uncertain/rejected delivery', async () => {
  for (const fetcher of [
    async () => { throw new Error(webhook); },
    async () => response('error', 429),
    async () => response('server failure', 500),
    async () => response('not-ok'),
    async () => ({ ok: true, status: 200, text: async () => { throw new Error(webhook); } }),
  ]) {
    let requests = 0;
    await assert.rejects(postToSlack({}, webhook, async (...args) => {
      requests++;
      return fetcher(...args);
    }), error => /Check #kubefleet before retrying/.test(error.message) && !error.message.includes(webhook));
    assert.equal(requests, 1);
  }
});

test('invalid commands never collect or post implicitly', async () => {
  for (const args of [[], ['post'], ['collect', 'one', 'two'], ['send', 'payload.json']]) {
    await assert.rejects(main(args, {}, () => { throw new Error('must not fetch'); }), /Usage:/);
  }
});

test('sample summary renders production headings, links, overflow, and warnings without raw JSON', () => {
  const preview = renderSamplePreview();
  assert.match(preview, /Sample data only/);
  assert.match(preview, /fictional, not live GitHub data/);
  assert.match(preview, /<h2>KubeFleet Weekly<\/h2>/);
  assert.match(preview, /<h3>Overview<\/h3>/);
  assert.match(preview, /Open issues: <strong>125<\/strong> \(\+5 over the last 7 days\)/);
  assert.match(preview, /Open PRs: <strong>32<\/strong> \(-3 over the last 7 days\)/);
  assert.match(preview, /<h3>Assigned issues needing attention \(7\)<\/h3>/);
  assert.match(preview, /<h3>PRs needing review \(2\)<\/h3>/);
  assert.match(preview, /<h3>Approved PRs awaiting maintainer action \(1\)<\/h3>/);
  assert.match(preview, /<a href="https:\/\/github.com\/kubefleet-dev\/kubefleet\/issues\/10001">#10001<\/a>/);
  assert.match(preview, /Assigned: sample-maintainer; updated 2026-12-01/);
  assert.match(preview, /requested: sample-reviewer/);
  assert.match(preview, /2 more not shown/);
  assert.match(preview, /Approval is not proof of passing checks or mergeability/);
  assert.doesNotMatch(preview, /"blocks"|<https:|<pre>/);
});

test('sample summary preserves the formatted content and safely escapes injected HTML and links', () => {
  const payload = renderDigest(digest({ assigned: [issue(1, {
    title: '<script>bad</script> & "quotes" [click](javascript:bad) <!channel>',
  })] }));
  const preview = renderSamplePreview(payload);
  assert.match(preview, /Assigned issues needing attention \(1\)/);
  assert.match(preview, /PRs needing review \(0\)/);
  assert.match(preview, /None\./);
  assert.match(preview, /&lt;script&gt;bad&lt;\/script&gt; &amp; &quot;quotes&quot;/);
  assert.match(preview, /&lt;!channel&gt;/);
  assert.doesNotMatch(preview, /<script>|href="javascript:|<!channel>/);
  assert.throws(() => renderSamplePreview({ blocks: [{ type: 'unknown' }] }), /Unsupported Slack block/);
});

test('sample command appends its readable summary without using network access or credentials', async () => {
  const dir = await mkdtemp(path.join(tmpdir(), 'kubefleet-weekly-'));
  try {
    const summary = path.join(dir, 'summary.md');
    execFileSync(process.execPath, [
      '--input-type=module', '--eval',
      `import { pathToFileURL } from 'node:url';
       globalThis.fetch = () => { throw new Error('Sample preview must not use the network'); };
       await import(pathToFileURL(process.argv[1]).href);`,
      fileURLToPath(new URL('./sample-preview.mjs', import.meta.url)),
    ], { env: { GITHUB_STEP_SUMMARY: summary } });
    assert.equal(await readFile(summary, 'utf8'), renderSamplePreview());
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});

