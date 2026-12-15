export interface PullRequestRef {
  number: number
  merged_at: string | null
  merge_commit_sha: string | null
}

export interface IssueComment {
  id: number
  body?: string | null
  created_at?: string | null
}

export interface GitHub {
  rest: {
    repos: {
      listPullRequestsAssociatedWithCommit(params: {
        owner: string
        repo: string
        commit_sha: string
      }): Promise<{ data: PullRequestRef[] }>
    }
    issues: {
      listComments(params: {
        owner: string
        repo: string
        issue_number: number
        per_page: number
        page: number
      }): Promise<{ data: IssueComment[] }>
      createComment(params: {
        owner: string
        repo: string
        issue_number: number
        body: string
      }): Promise<{ data: { id: number } }>
      updateComment(params: {
        owner: string
        repo: string
        comment_id: number
        body: string
      }): Promise<{ data: { id: number } }>
    }
  }
}

export interface Core {
  setFailed(message: string): void
  setOutput(name: string, value: string): void
}

export interface ActionContext {
  repo: { owner: string; repo: string }
  payload: object
}

export interface RawInputs {
  branch: string
  appSlug: string
  checkName: string
  commentMode: string
  header: string
}

export type CommentMode = 'update' | 'create'

interface Inputs {
  branch: string
  appSlug: string
  header: string
  commentMode: CommentMode
  namePattern: RegExp | null
}

export interface CheckRun {
  id: number | string
  name: string
  status: string
  conclusion: string | null
  head_sha: string
  details_url: string | null
  started_at: string | null
  completed_at: string | null
  external_id: string
  headBranch: string | null
  appSlug: string
}

const PAGE_SIZE = 100

const ICONS = {
  success: '✅',
  failure: '❌',
  cancelled: '⚪',
  neutral: '⚪',
  timed_out: '⏱️',
  skipped: '⏭️',
  action_required: '⚠️',
} as const

type KnownConclusion = keyof typeof ICONS

const MARKER_RE =
  /<!-- workers-deploy-comment name="([^"]*)" run-id="([^"]*)" status="([^"]*)"(?: external-id="([^"]*)")? -->/

interface Marker {
  name: string
  runId: string
  status: string
  externalId: string
}

interface MatchedComment {
  id: number
  marker: Marker
  created_at: string
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

function readString(value: unknown): string {
  return typeof value === 'string' ? value : ''
}

function readNullableString(value: unknown): string | null {
  return typeof value === 'string' ? value : null
}

function readId(value: unknown): number | string {
  if (typeof value === 'number' || typeof value === 'string') return value
  return 'undefined'
}

function readCheckRun(value: unknown): CheckRun | undefined {
  if (!isRecord(value)) return undefined
  const suite = isRecord(value.check_suite) ? value.check_suite : null
  const app = isRecord(value.app) ? value.app : null
  const headBranch = suite === null ? null : readNullableString(suite.head_branch)
  const appSlug = app === null ? '' : readString(app.slug)
  return {
    id: readId(value.id),
    name: readString(value.name),
    status: readString(value.status),
    conclusion: readNullableString(value.conclusion),
    head_sha: readString(value.head_sha),
    details_url: readNullableString(value.details_url),
    started_at: readNullableString(value.started_at),
    completed_at: readNullableString(value.completed_at),
    external_id: readString(value.external_id),
    headBranch,
    appSlug,
  }
}

function parseInputs(raw: RawInputs): Inputs | string {
  if (raw.commentMode !== 'update' && raw.commentMode !== 'create') {
    return 'comment-mode must be update or create'
  }
  let namePattern: RegExp | null = null
  if (raw.checkName !== '') {
    try {
      namePattern = new RegExp(raw.checkName)
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err)
      return 'check-name is not a valid regular expression: ' + message
    }
  }
  return {
    branch: raw.branch,
    appSlug: raw.appSlug,
    header: raw.header,
    commentMode: raw.commentMode,
    namePattern,
  }
}

function isKnownConclusion(value: string): value is KnownConclusion {
  return Object.prototype.hasOwnProperty.call(ICONS, value)
}

function iconFor(checkRun: CheckRun): string {
  if (checkRun.status !== 'completed') return '🟡'
  if (checkRun.conclusion !== null && isKnownConclusion(checkRun.conclusion)) {
    return ICONS[checkRun.conclusion]
  }
  return '❔'
}

function tableCell(value: string): string {
  return value.replace(/\|/g, '\\|').replace(/\r?\n/g, ' ')
}

function markerLine(checkRun: CheckRun): string {
  const externalId = encodeURIComponent(checkRun.external_id)
  const name = encodeURIComponent(checkRun.name)
  return (
    '<!-- workers-deploy-comment' +
    ' name="' + name + '"' +
    ' run-id="' + String(checkRun.id) + '"' +
    ' status="' + checkRun.status + '"' +
    ' external-id="' + externalId + '" -->'
  )
}

function renderBody(owner: string, repo: string, checkRun: CheckRun, header: string): string {
  const sha = checkRun.head_sha
  const short = sha.slice(0, 7)
  const commit = sha
    ? '[`' + short + '`](https://github.com/' + owner + '/' + repo + '/commit/' + sha + ')'
    : ''
  const buildName = tableCell(checkRun.name)
  const build = checkRun.details_url ? '[' + buildName + '](' + checkRun.details_url + ')' : buildName
  const started = checkRun.started_at ?? ''
  const finished = checkRun.completed_at ?? ''
  return [
    markerLine(checkRun),
    '',
    '## ' + iconFor(checkRun) + ' ' + tableCell(header),
    '',
    '| | |',
    '| --- | --- |',
    '| Commit | ' + commit + ' |',
    '| Build | ' + build + ' |',
    '| Started | ' + started + ' |',
    '| Finished | ' + finished + ' |',
    '',
  ].join('\n')
}

function skipReason(checkRun: CheckRun, inputs: Inputs): string {
  if (checkRun.headBranch !== inputs.branch) return 'branch'
  if (!checkRun.appSlug.includes(inputs.appSlug)) return 'app-slug'
  if (inputs.namePattern && !inputs.namePattern.test(checkRun.name)) return 'check-name'
  return ''
}

function selectPullRequest(pulls: PullRequestRef[], headSha: string): PullRequestRef | undefined {
  const merged = pulls.filter((pr) => pr.merged_at)
  const exact = merged.find((pr) => pr.merge_commit_sha === headSha)
  if (exact) return exact
  return merged[0]
}

function parseMarker(body: string | null | undefined): Marker | undefined {
  if (typeof body !== 'string') return undefined
  const match = MARKER_RE.exec(body)
  if (!match) return undefined
  return {
    name: match[1] ?? '',
    runId: match[2] ?? '',
    status: match[3] ?? '',
    externalId: match[4] === undefined ? '' : match[4],
  }
}

function laterComment(comment: IssueComment, best: MatchedComment): boolean {
  const created = comment.created_at ?? ''
  if (created !== best.created_at) return created > best.created_at
  return comment.id > best.id
}

function newestMatch(comments: IssueComment[], checkName: string): MatchedComment | undefined {
  const encoded = encodeURIComponent(checkName)
  let best: MatchedComment | undefined
  for (const comment of comments) {
    const marker = parseMarker(comment.body)
    if (!marker || marker.name !== encoded) continue
    if (!best || laterComment(comment, best)) {
      best = {
        id: comment.id,
        marker,
        created_at: comment.created_at ?? '',
      }
    }
  }
  return best
}

function isStale(marker: Marker, checkRun: CheckRun): boolean {
  if (marker.status !== 'completed') return false
  if (checkRun.status === 'completed') return false
  if (marker.runId === String(checkRun.id)) return true
  const externalId = encodeURIComponent(checkRun.external_id)
  return externalId !== '' && marker.externalId === externalId
}

async function listComments(
  github: GitHub,
  owner: string,
  repo: string,
  issueNumber: number,
): Promise<IssueComment[]> {
  const all: IssueComment[] = []
  const seen = new Set<number>()
  let page = 1
  for (;;) {
    const response = await github.rest.issues.listComments({
      owner,
      repo,
      issue_number: issueNumber,
      per_page: PAGE_SIZE,
      page,
    })
    const data = response.data
    const first = data[0]
    if (!first) return all
    if (seen.has(first.id)) return all
    for (const comment of data) {
      if (seen.has(comment.id)) continue
      seen.add(comment.id)
      all.push(comment)
    }
    if (data.length < PAGE_SIZE) return all
    page += 1
  }
}

function setOutputs(core: Core, prNumber: string, commentId: string, skipped: string): void {
  core.setOutput('pr-number', prNumber)
  core.setOutput('comment-id', commentId)
  core.setOutput('skipped', skipped)
}

function finishSkip(core: Core, skipped: string): void {
  setOutputs(core, '', '', skipped)
}

export function readRawInputs(
  getInput: (name: string, options?: { trimWhitespace?: boolean }) => string,
): RawInputs {
  const read = (name: string): string => getInput(name, { trimWhitespace: false })
  return {
    branch: read('branch'),
    appSlug: read('app-slug'),
    checkName: read('check-name'),
    commentMode: read('comment-mode'),
    header: read('header'),
  }
}

export async function run(deps: {
  github: GitHub
  context: ActionContext
  core: Core
  inputs: RawInputs
}): Promise<void> {
  const payload: object = deps.context.payload
  const checkRun = readCheckRun('check_run' in payload ? payload.check_run : undefined)
  if (!checkRun) {
    deps.core.setFailed('check_run is missing from the event payload')
    return
  }

  const parsed = parseInputs(deps.inputs)
  if (typeof parsed === 'string') {
    deps.core.setFailed(parsed)
    return
  }

  const reason = skipReason(checkRun, parsed)
  if (reason) {
    finishSkip(deps.core, reason)
    return
  }

  const owner = deps.context.repo.owner
  const repo = deps.context.repo.repo
  const response = await deps.github.rest.repos.listPullRequestsAssociatedWithCommit({
    owner,
    repo,
    commit_sha: checkRun.head_sha,
  })
  const pr = selectPullRequest(response.data, checkRun.head_sha)
  if (!pr) {
    finishSkip(deps.core, 'direct-push')
    return
  }

  const body = renderBody(owner, repo, checkRun, parsed.header)
  if (parsed.commentMode === 'update') {
    const comments = await listComments(deps.github, owner, repo, pr.number)
    const existing = newestMatch(comments, checkRun.name)
    if (existing && isStale(existing.marker, checkRun)) {
      finishSkip(deps.core, 'stale-event')
      return
    }
    if (existing) {
      const updated = await deps.github.rest.issues.updateComment({
        owner,
        repo,
        comment_id: existing.id,
        body,
      })
      setOutputs(deps.core, String(pr.number), String(updated.data.id), '')
      return
    }
  }

  const created = await deps.github.rest.issues.createComment({
    owner,
    repo,
    issue_number: pr.number,
    body,
  })
  setOutputs(deps.core, String(pr.number), String(created.data.id), '')
}
