import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { readRawInputs, run, type RawInputs } from '../src/main'

const HEAD_SHA = 'e812e258fe329dd5a8777b1087bb9b02ae8586a0'
const EXTERNAL_ID = '697e0b97-4c12-404d-bcd7-108758550395'
const CHECK_NAME = 'Workers Builds: rss-reader'
const DETAILS_URL = 'https://dash.cloudflare.com/build/1'

interface CheckRunInput {
  id?: number
  name?: string
  status?: string
  conclusion?: string | null
  head_sha?: string
  details_url?: string | null
  started_at?: string | null
  completed_at?: string | null
  external_id?: string
  check_suite?: { head_branch: string | null } | null
  app?: { slug: string } | null
}

interface PullInput {
  number: number
  merged_at: string | null
  merge_commit_sha: string | null
}

interface CommentInput {
  id: number
  body?: string | null
  created_at?: string | null
}

interface Call {
  op: string
  args: {
    commit_sha?: string
    page?: number
    per_page?: number
    issue_number?: number
    comment_id?: number
    body?: string
  }
}

function marker(fields: { name: string; runId: number; status: string; externalId: string }): string {
  return `<!-- workers-deploy-comment name="${encodeURIComponent(fields.name)}" run-id="${fields.runId}" status="${fields.status}" external-id="${encodeURIComponent(fields.externalId)}" -->`
}

function checkRun(overrides: CheckRunInput = {}): CheckRunInput {
  return {
    id: 145859764416,
    name: CHECK_NAME,
    status: 'completed',
    conclusion: 'success',
    head_sha: HEAD_SHA,
    details_url: DETAILS_URL,
    started_at: '2026-12-05T22:51:22Z',
    completed_at: '2026-12-05T22:52:09Z',
    external_id: EXTERNAL_ID,
    check_suite: { head_branch: 'main' },
    app: { slug: 'cloudflare-workers-and-pages' },
    ...overrides,
  }
}

function mergedPull(overrides: Partial<PullInput> = {}): PullInput {
  return {
    number: 149,
    merged_at: '2026-12-05T22:51:06Z',
    merge_commit_sha: HEAD_SHA,
    ...overrides,
  }
}

function rawInputs(overrides: Partial<RawInputs> = {}): RawInputs {
  return {
    branch: 'main',
    appSlug: 'cloudflare-workers-and-pages',
    checkName: '',
    commentMode: 'update',
    header: 'Production deploy',
    ...overrides,
  }
}

const INPUT_TO_RAW: Record<string, keyof RawInputs> = {
  INPUT_BRANCH: 'branch',
  INPUT_APP_SLUG: 'appSlug',
  INPUT_CHECK_NAME: 'checkName',
  INPUT_COMMENT_MODE: 'commentMode',
  INPUT_HEADER: 'header',
}

function inputsFromEnvKeys(overrides: Record<string, string> | undefined): RawInputs {
  const raw = rawInputs()
  if (!overrides) return raw
  for (const [key, value] of Object.entries(overrides)) {
    const field = INPUT_TO_RAW[key]
    if (!field) throw new Error('unknown input ' + key)
    raw[field] = value
  }
  return raw
}

function harness(options: {
  payload: { check_run?: unknown }
  pulls?: PullInput[]
  comments?: CommentInput[]
}) {
  const pulls = options.pulls ?? []
  const comments = options.comments ?? []
  const outputs: Record<string, string> = {}
  const failures: string[] = []
  const calls: Call[] = []
  const core = {
    setFailed(message: string) {
      failures.push(message)
    },
    setOutput(name: string, value: string) {
      outputs[name] = value
    },
  }
  const github = {
    rest: {
      repos: {
        async listPullRequestsAssociatedWithCommit(args: { commit_sha: string }) {
          calls.push({ op: 'pulls', args })
          return { data: pulls }
        },
      },
      issues: {
        async listComments(args: { page: number; per_page: number; issue_number: number }) {
          calls.push({ op: 'list', args })
          const start = (args.page - 1) * args.per_page
          return { data: comments.slice(start, start + args.per_page) }
        },
        async createComment(args: { issue_number: number; body: string }) {
          calls.push({ op: 'create', args })
          return { data: { id: 501 } }
        },
        async updateComment(args: { comment_id: number; body: string }) {
          calls.push({ op: 'update', args })
          return { data: { id: args.comment_id } }
        },
      },
    },
  }
  const context = {
    repo: { owner: 'ss49919201', repo: 'rss-reader' },
    payload: options.payload,
  }
  return { github, context, core, outputs, failures, calls }
}

function ops(calls: Call[], op: string): Call[] {
  return calls.filter((call) => call.op === op)
}

function firstCall(calls: Call[], op: string): Call {
  const found = ops(calls, op)[0]
  if (!found) throw new Error('missing ' + op)
  return found
}

function writtenBody(calls: Call[]): string {
  const written = calls.filter((call) => call.op === 'create' || call.op === 'update')
  assert.equal(written.length, 1)
  const body = written[0]?.args.body
  if (body === undefined) throw new Error('missing comment body')
  return body
}

async function execute(options: {
  payload: { check_run?: unknown }
  pulls?: PullInput[]
  comments?: CommentInput[]
  inputs?: Record<string, string>
}) {
  const env = harness(options)
  await run({
    github: env.github,
    context: env.context,
    core: env.core,
    inputs: inputsFromEnvKeys(options.inputs),
  })
  return env
}

describe('workers deploy comment', { concurrency: false }, () => {
  it('keeps input whitespace when the toolkit is told not to trim', () => {
    const raw = readRawInputs((name, options) => {
      assert.equal(options?.trimWhitespace, false)
      return ' ' + name + ' '
    })
    assert.equal(raw.branch, ' branch ')
    assert.equal(raw.appSlug, ' app-slug ')
    assert.equal(raw.checkName, ' check-name ')
    assert.equal(raw.commentMode, ' comment-mode ')
    assert.equal(raw.header, ' header ')
  })

  it('fails when check_run is missing', async () => {
    for (const payload of [{}, { check_run: null }]) {
      const env = await execute({ payload, pulls: [mergedPull()] });
      assert.equal(env.failures.length, 1);
      assert.match(env.failures[0], /check_run/);
      assert.equal(env.calls.length, 0);
    }
  });

  it('fails when comment-mode is not update or create', async () => {
    const env = await execute({
      inputs: { INPUT_COMMENT_MODE: 'append' },
      payload: { check_run: checkRun() },
      pulls: [mergedPull()],
    });
    assert.equal(env.failures.length, 1);
    assert.match(env.failures[0], /comment-mode/);
    assert.equal(ops(env.calls, 'create').length, 0);
  });

  it('fails when check-name is not a valid regular expression', async () => {
    const env = await execute({
      inputs: { INPUT_CHECK_NAME: '(' },
      payload: { check_run: checkRun({ check_suite: { head_branch: 'preview' } }) },
    });
    assert.equal(env.failures.length, 1);
    assert.match(env.failures[0], /check-name/);
    assert.equal(env.outputs.skipped, undefined);
  });

  it('skips a check on another branch', async () => {
    const env = await execute({
      payload: { check_run: checkRun({ check_suite: { head_branch: 'feat/dark-ui' } }) },
      pulls: [mergedPull()],
    });
    assert.deepEqual(env.failures, []);
    assert.equal(env.outputs.skipped, 'branch');
    assert.equal(env.outputs['pr-number'], '');
    assert.equal(env.outputs['comment-id'], '');
    assert.equal(env.calls.length, 0);
  });

  it('skips a check whose app slug does not contain app-slug', async () => {
    const env = await execute({
      payload: { check_run: checkRun({ app: { slug: 'github-actions' } }) },
      pulls: [mergedPull()],
    });
    assert.equal(env.outputs.skipped, 'app-slug');
    assert.equal(env.calls.length, 0);
  });

  it('skips when the app is missing', async () => {
    const env = await execute({
      payload: { check_run: checkRun({ app: null }) },
    });
    assert.equal(env.outputs.skipped, 'app-slug');
  });

  it('accepts an app slug that contains the configured substring', async () => {
    const env = await execute({
      inputs: { INPUT_APP_SLUG: 'cloudflare' },
      payload: { check_run: checkRun({ app: { slug: 'cloudflare-workers-and-pages' } }) },
      pulls: [mergedPull()],
    });
    assert.equal(env.outputs.skipped, '');
    assert.equal(ops(env.calls, 'create').length, 1);
  });

  it('matches an unrelated slug when app-slug is the substring cloudflare', async () => {
    const env = await execute({
      inputs: { INPUT_APP_SLUG: 'cloudflare' },
      payload: { check_run: checkRun({ app: { slug: 'acme-cloudflare-bot' } }) },
      pulls: [mergedPull()],
    });
    assert.equal(env.outputs.skipped, '');
    assert.equal(ops(env.calls, 'create').length, 1);
  });

  it('skips when check-name does not match', async () => {
    const env = await execute({
      inputs: { INPUT_CHECK_NAME: '^Workers Builds:' },
      payload: { check_run: checkRun({ name: 'CI' }) },
      pulls: [mergedPull()],
    });
    assert.equal(env.outputs.skipped, 'check-name');
    assert.equal(env.calls.length, 0);
  });

  it('comments when check-name matches', async () => {
    const env = await execute({
      inputs: { INPUT_CHECK_NAME: '^Workers Builds:' },
      payload: { check_run: checkRun() },
      pulls: [mergedPull()],
    });
    assert.equal(env.outputs.skipped, '');
    assert.equal(env.outputs['pr-number'], '149');
  });

  it('skips a direct push that has no merged pull request', async () => {
    const env = await execute({
      payload: { check_run: checkRun() },
      pulls: [],
    });
    assert.equal(env.outputs.skipped, 'direct-push');
    assert.equal(firstCall(env.calls, 'pulls').args.commit_sha, HEAD_SHA);
    assert.equal(ops(env.calls, 'create').length, 0);
  });

  it('skips when every associated pull request is still open', async () => {
    const env = await execute({
      payload: { check_run: checkRun() },
      pulls: [mergedPull({ merged_at: null, number: 150 })],
    });
    assert.equal(env.outputs.skipped, 'direct-push');
    assert.equal(ops(env.calls, 'create').length, 0);
  });

  it('prefers the merged pull request whose merge commit is this sha', async () => {
    const env = await execute({
      payload: { check_run: checkRun() },
      pulls: [
        mergedPull({ number: 10, merge_commit_sha: 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa' }),
        mergedPull({ number: 149, merge_commit_sha: HEAD_SHA }),
      ],
    });
    assert.equal(firstCall(env.calls, 'create').args.issue_number, 149);
    assert.equal(env.outputs['pr-number'], '149');
  });

  it('falls back to the first merged pull request', async () => {
    const env = await execute({
      payload: { check_run: checkRun() },
      pulls: [
        mergedPull({ number: 7, merged_at: null }),
        mergedPull({ number: 8, merge_commit_sha: 'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb' }),
        mergedPull({ number: 9, merge_commit_sha: 'cccccccccccccccccccccccccccccccccccccccc' }),
      ],
    });
    assert.equal(firstCall(env.calls, 'create').args.issue_number, 8);
  });

  it('writes the marker, icon, commit, build link, and times', async () => {
    const env = await execute({
      payload: { check_run: checkRun() },
      pulls: [mergedPull()],
    });
    const body = writtenBody(env.calls);
    const lines = body.split('\n');
    assert.equal(lines[0], marker({
      name: CHECK_NAME,
      runId: 145859764416,
      status: 'completed',
      externalId: EXTERNAL_ID,
    }));
    assert.equal(lines[2], '## ✅ Production deploy');
    assert.ok(body.includes('[`e812e25`](https://github.com/ss49919201/rss-reader/commit/' + HEAD_SHA + ')'));
    assert.ok(body.includes('[Workers Builds: rss-reader](' + DETAILS_URL + ')'));
    assert.ok(body.includes('| Started | 2026-12-05T22:51:22Z |'));
    assert.ok(body.includes('| Finished | 2026-12-05T22:52:09Z |'));
    assert.equal(env.outputs['comment-id'], '501');
    assert.equal(env.outputs.skipped, '');
  });

  it('uses the header input and encodes names that contain spaces and quotes', async () => {
    const name = 'Workers "Builds"';
    const env = await execute({
      inputs: { INPUT_HEADER: 'Ship' },
      payload: { check_run: checkRun({ name }) },
      pulls: [mergedPull()],
    });
    const body = writtenBody(env.calls);
    const markerLine = marker({
      name,
      runId: 145859764416,
      status: 'completed',
      externalId: EXTERNAL_ID,
    });
    assert.ok(body.startsWith(markerLine));
    assert.ok(markerLine.includes('Workers%20%22Builds%22'));
    assert.equal(markerLine.includes('"Builds"'), false);
    assert.ok(body.includes('## ✅ Ship'));
    assert.ok(body.includes('| Build | [Workers "Builds"](' + DETAILS_URL + ') |'));
  });

  it('places a multi-line header on one heading line', async () => {
    const env = await execute({
      inputs: { INPUT_HEADER: 'Production\ndeploy' },
      payload: { check_run: checkRun() },
      pulls: [mergedPull()],
    });
    const body = writtenBody(env.calls);
    assert.ok(body.includes('## ✅ Production deploy'));
    assert.equal(body.includes('## ✅ Production\n'), false);
  });

  it('picks an icon from the conclusion, and a pending icon before completion', async () => {
    const cases: Array<[CheckRunInput, string]> = [
      [{ status: 'completed', conclusion: 'success' }, '✅'],
      [{ status: 'completed', conclusion: 'failure' }, '❌'],
      [{ status: 'completed', conclusion: 'cancelled' }, '⚪'],
      [{ status: 'completed', conclusion: 'neutral' }, '⚪'],
      [{ status: 'completed', conclusion: 'timed_out' }, '⏱️'],
      [{ status: 'completed', conclusion: 'skipped' }, '⏭️'],
      [{ status: 'completed', conclusion: 'action_required' }, '⚠️'],
      [{ status: 'completed', conclusion: 'stale' }, '❔'],
      [{ status: 'in_progress', conclusion: null, completed_at: null }, '🟡'],
      [{ status: 'queued', conclusion: null, completed_at: null }, '🟡'],
    ];
    for (const [overrides, icon] of cases) {
      const env = await execute({
        payload: { check_run: checkRun(overrides) },
        pulls: [mergedPull()],
      });
      const body = writtenBody(env.calls);
      assert.ok(body.includes('## ' + icon + ' Production deploy'), icon);
    }
  });

  it('leaves the build name as text when details_url is missing', async () => {
    const env = await execute({
      payload: { check_run: checkRun({ details_url: null }) },
      pulls: [mergedPull()],
    });
    const body = writtenBody(env.calls);
    assert.ok(body.includes('| Build | Workers Builds: rss-reader |'));
    assert.equal(body.includes('](null)'), false);
  });

  it('creates a comment when update mode has no earlier marker', async () => {
    const env = await execute({
      payload: { check_run: checkRun() },
      pulls: [mergedPull()],
      comments: [{ id: 1, body: 'unrelated', created_at: '2026-12-05T00:00:00Z' }],
    });
    assert.equal(ops(env.calls, 'create').length, 1);
    assert.equal(ops(env.calls, 'update').length, 0);
  });

  it('updates the newest comment with the same check name', async () => {
    const encoded = marker({
      name: CHECK_NAME,
      runId: 11,
      status: 'in_progress',
      externalId: EXTERNAL_ID,
    });
    const older = marker({
      name: CHECK_NAME,
      runId: 10,
      status: 'completed',
      externalId: 'other-build',
    });
    const env = await execute({
      payload: { check_run: checkRun({ id: 12, status: 'completed', conclusion: 'success' }) },
      pulls: [mergedPull()],
      comments: [
        { id: 30, body: 'note\n' + encoded, created_at: '2026-12-05T02:00:00Z' },
        { id: 20, body: older, created_at: '2026-12-05T01:00:00Z' },
        {
          id: 40,
          body: marker({
            name: 'Workers Builds: other',
            runId: 99,
            status: 'completed',
            externalId: 'zzz',
          }),
          created_at: '2026-12-05T03:00:00Z',
        },
      ],
    });
    const update = firstCall(env.calls, 'update');
    assert.equal(ops(env.calls, 'update').length, 1);
    assert.equal(update.args.comment_id, 30);
    assert.equal(ops(env.calls, 'create').length, 0);
    assert.ok(update.args.body?.includes('run-id="12"'));
    assert.equal(env.outputs['comment-id'], '30');
  });

  it('reads every comment page before it chooses', async () => {
    const comments = [];
    for (let id = 1; id <= 100; id += 1) {
      comments.push({ id, body: 'note ' + id, created_at: '2026-12-01T00:00:00Z' });
    }
    comments.push({
      id: 101,
      body: marker({
        name: CHECK_NAME,
        runId: 3,
        status: 'in_progress',
        externalId: EXTERNAL_ID,
      }),
      created_at: '2026-12-05T00:00:00Z',
    });
    const env = await execute({
      payload: { check_run: checkRun() },
      pulls: [mergedPull()],
      comments,
    });
    const lists = ops(env.calls, 'list');
    assert.deepEqual(lists.map((call) => call.args.page), [1, 2]);
    assert.equal(lists[0].args.per_page, 100);
    assert.equal(lists[0].args.issue_number, 149);
    assert.equal(firstCall(env.calls, 'update').args.comment_id, 101);
  });

  it('does not overwrite a completed comment with an older event for the same run', async () => {
    const env = await execute({
      payload: {
        check_run: checkRun({
          id: 145859764416,
          status: 'in_progress',
          conclusion: null,
          completed_at: null,
        }),
      },
      pulls: [mergedPull()],
      comments: [{
        id: 9,
        body: marker({
          name: CHECK_NAME,
          runId: 145859764416,
          status: 'completed',
          externalId: EXTERNAL_ID,
        }),
        created_at: '2026-12-05T22:52:09Z',
      }],
    });
    assert.equal(env.outputs.skipped, 'stale-event');
    assert.equal(env.outputs['pr-number'], '');
    assert.equal(env.outputs['comment-id'], '');
    assert.equal(ops(env.calls, 'update').length, 0);
    assert.equal(ops(env.calls, 'create').length, 0);
  });

  it('does not overwrite a completed comment with the in-progress run of the same build', async () => {
    const env = await execute({
      payload: {
        check_run: checkRun({
          id: 145859541970,
          status: 'in_progress',
          conclusion: null,
          completed_at: null,
          external_id: EXTERNAL_ID,
        }),
      },
      pulls: [mergedPull()],
      comments: [{
        id: 9,
        body: marker({
          name: CHECK_NAME,
          runId: 145859764416,
          status: 'completed',
          externalId: EXTERNAL_ID,
        }),
        created_at: '2026-12-05T22:52:09Z',
      }],
    });
    assert.equal(env.outputs.skipped, 'stale-event');
    assert.equal(ops(env.calls, 'update').length, 0);
  });

  it('updates a completed comment when a new build starts', async () => {
    const env = await execute({
      payload: {
        check_run: checkRun({
          id: 200,
          status: 'in_progress',
          conclusion: null,
          completed_at: null,
          external_id: 'new-build',
        }),
      },
      pulls: [mergedPull()],
      comments: [{
        id: 9,
        body: marker({
          name: CHECK_NAME,
          runId: 100,
          status: 'completed',
          externalId: EXTERNAL_ID,
        }),
        created_at: '2026-12-05T22:52:09Z',
      }],
    });
    assert.equal(ops(env.calls, 'update').length, 1);
    assert.equal(env.outputs.skipped, '');
    assert.ok(firstCall(env.calls, 'update').args.body?.includes('## 🟡 Production deploy'));
  });

  it('creates a new comment in create mode even when one already exists', async () => {
    const env = await execute({
      inputs: { INPUT_COMMENT_MODE: 'create' },
      payload: {
        check_run: checkRun({ status: 'in_progress', conclusion: null, completed_at: null }),
      },
      pulls: [mergedPull()],
      comments: [{
        id: 9,
        body: marker({
          name: CHECK_NAME,
          runId: 145859764416,
          status: 'completed',
          externalId: EXTERNAL_ID,
        }),
        created_at: '2026-12-05T22:52:09Z',
      }],
    });
    assert.equal(ops(env.calls, 'create').length, 1);
    assert.equal(ops(env.calls, 'update').length, 0);
    assert.equal(env.outputs['comment-id'], '501');
  });
});
