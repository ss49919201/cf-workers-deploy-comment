'use strict';

const PAGE_SIZE = 100;

const ICONS = {
  success: '✅',
  failure: '❌',
  cancelled: '⚪',
  neutral: '⚪',
  timed_out: '⏱️',
  skipped: '⏭️',
  action_required: '⚠️',
};

const MARKER_RE = /<!-- workers-deploy-comment name="([^"]*)" run-id="([^"]*)" status="([^"]*)"(?: external-id="([^"]*)")? -->/;

function envValue(name) {
  const value = process.env[name];
  if (value === undefined) return '';
  return value;
}

function readInputs() {
  return {
    branch: envValue('INPUT_BRANCH'),
    appSlug: envValue('INPUT_APP_SLUG'),
    checkName: envValue('INPUT_CHECK_NAME'),
    commentMode: envValue('INPUT_COMMENT_MODE'),
    header: envValue('INPUT_HEADER'),
  };
}

function iconFor(checkRun) {
  if (checkRun.status !== 'completed') return '🟡';
  return ICONS[checkRun.conclusion] || '❔';
}

function tableCell(value) {
  return String(value).replace(/\|/g, '\\|').replace(/\r?\n/g, ' ');
}

function markerLine(checkRun) {
  const externalId = encodeURIComponent(checkRun.external_id || '');
  const name = encodeURIComponent(checkRun.name || '');
  return '<!-- workers-deploy-comment'
    + ' name="' + name + '"'
    + ' run-id="' + checkRun.id + '"'
    + ' status="' + checkRun.status + '"'
    + ' external-id="' + externalId + '" -->';
}

function renderBody({ owner, repo, checkRun, header }) {
  const sha = checkRun.head_sha || '';
  const short = sha.slice(0, 7);
  const commit = sha
    ? '[`' + short + '`](https://github.com/' + owner + '/' + repo + '/commit/' + sha + ')'
    : '';
  const buildName = tableCell(checkRun.name || '');
  const build = checkRun.details_url ? '[' + buildName + '](' + checkRun.details_url + ')' : buildName;
  return [
    markerLine(checkRun),
    '',
    '## ' + iconFor(checkRun) + ' ' + tableCell(header),
    '',
    '| | |',
    '| --- | --- |',
    '| Commit | ' + commit + ' |',
    '| Build | ' + build + ' |',
    '| Started | ' + (checkRun.started_at || '') + ' |',
    '| Finished | ' + (checkRun.completed_at || '') + ' |',
    '',
  ].join('\n');
}

function skipReason(checkRun, inputs, namePattern) {
  const suite = checkRun.check_suite;
  const headBranch = suite ? suite.head_branch : undefined;
  if (headBranch !== inputs.branch) return 'branch';
  const app = checkRun.app;
  const slug = app && typeof app.slug === 'string' ? app.slug : '';
  if (!slug.includes(inputs.appSlug)) return 'app-slug';
  if (namePattern && !namePattern.test(checkRun.name || '')) return 'check-name';
  return '';
}

function selectPullRequest(pulls, headSha) {
  const merged = [];
  for (const pr of pulls) {
    if (pr.merged_at) merged.push(pr);
  }
  for (const pr of merged) {
    if (pr.merge_commit_sha === headSha) return pr;
  }
  if (merged.length > 0) return merged[0];
  return null;
}

function parseMarker(body) {
  if (typeof body !== 'string') return null;
  const match = MARKER_RE.exec(body);
  if (!match) return null;
  return {
    name: match[1],
    runId: match[2],
    status: match[3],
    externalId: match[4] === undefined ? '' : match[4],
  };
}

function laterComment(comment, best) {
  const created = comment.created_at || '';
  if (created !== best.created_at) return created > best.created_at;
  return comment.id > best.id;
}

function newestMatch(comments, checkName) {
  const encoded = encodeURIComponent(checkName);
  let best = null;
  for (const comment of comments) {
    const marker = parseMarker(comment.body);
    if (!marker || marker.name !== encoded) continue;
    if (!best || laterComment(comment, best)) {
      best = {
        id: comment.id,
        marker,
        created_at: comment.created_at || '',
      };
    }
  }
  return best;
}

function isStale(marker, checkRun) {
  if (marker.status !== 'completed') return false;
  if (checkRun.status === 'completed') return false;
  if (marker.runId === String(checkRun.id)) return true;
  const externalId = encodeURIComponent(checkRun.external_id || '');
  return externalId !== '' && marker.externalId === externalId;
}

async function listComments(github, owner, repo, issueNumber) {
  const all = [];
  const seen = new Set();
  let page = 1;
  for (;;) {
    const response = await github.rest.issues.listComments({
      owner,
      repo,
      issue_number: issueNumber,
      per_page: PAGE_SIZE,
      page,
    });
    const data = response.data;
    if (data.length === 0) return all;
    if (seen.has(data[0].id)) return all;
    for (const comment of data) {
      if (seen.has(comment.id)) continue;
      seen.add(comment.id);
      all.push(comment);
    }
    if (data.length < PAGE_SIZE) return all;
    page += 1;
  }
}

function setOutputs(core, prNumber, commentId, skipped) {
  core.setOutput('pr-number', prNumber);
  core.setOutput('comment-id', commentId);
  core.setOutput('skipped', skipped);
}

function finishSkip(core, skipped) {
  setOutputs(core, '', '', skipped);
}

async function run({ github, context, core }) {
  const payload = context.payload;
  const checkRun = payload && payload.check_run;
  if (!checkRun) {
    core.setFailed('check_run is missing from the event payload');
    return;
  }

  const inputs = readInputs();
  if (inputs.commentMode !== 'update' && inputs.commentMode !== 'create') {
    core.setFailed('comment-mode must be update or create');
    return;
  }

  let namePattern = null;
  if (inputs.checkName !== '') {
    try {
      namePattern = new RegExp(inputs.checkName);
    } catch (err) {
      core.setFailed('check-name is not a valid regular expression: ' + err.message);
      return;
    }
  }

  const reason = skipReason(checkRun, inputs, namePattern);
  if (reason) {
    finishSkip(core, reason);
    return;
  }

  const owner = context.repo.owner;
  const repo = context.repo.repo;
  const response = await github.rest.repos.listPullRequestsAssociatedWithCommit({
    owner,
    repo,
    commit_sha: checkRun.head_sha,
  });
  const pr = selectPullRequest(response.data, checkRun.head_sha);
  if (!pr) {
    finishSkip(core, 'direct-push');
    return;
  }

  const body = renderBody({ owner, repo, checkRun, header: inputs.header });
  if (inputs.commentMode === 'update') {
    const comments = await listComments(github, owner, repo, pr.number);
    const existing = newestMatch(comments, checkRun.name || '');
    if (existing && isStale(existing.marker, checkRun)) {
      finishSkip(core, 'stale-event');
      return;
    }
    if (existing) {
      const updated = await github.rest.issues.updateComment({
        owner,
        repo,
        comment_id: existing.id,
        body,
      });
      setOutputs(core, String(pr.number), String(updated.data.id), '');
      return;
    }
  }

  const created = await github.rest.issues.createComment({
    owner,
    repo,
    issue_number: pr.number,
    body,
  });
  setOutputs(core, String(pr.number), String(created.data.id), '');
}

module.exports = { run };
