# cf-workers-deploy-comment

Comment on the merged pull request with the production result of Cloudflare Workers Builds.

Cloudflare comments on preview builds. The production build is the Workers Builds check that runs on the default branch after the merge, and Cloudflare does not comment on that build. This action posts that comment.

Use `ss49919201/cf-workers-deploy-comment@v1` after the `v1` tag exists. Until that tag exists, pin `uses` to a commit SHA. The hidden marker in each comment keeps the name `workers-deploy-comment`.

## Add the workflow

`check_run` workflows run only from the default branch. Commit this file on that branch.

```yaml
name: Deploy comment
on:
  check_run:
    types: [created, completed]
permissions:
  contents: read
  pull-requests: write
concurrency:
  group: deploy-comment-${{ github.event.check_run.head_sha }}-${{ github.event.check_run.name }}
  cancel-in-progress: false
jobs:
  comment:
    if: >-
      github.event.check_run.check_suite.head_branch == github.event.repository.default_branch &&
      contains(github.event.check_run.app.slug, 'cloudflare-workers-and-pages')
    runs-on: ubuntu-latest
    steps:
      - uses: ss49919201/cf-workers-deploy-comment@v1
```

`created` and `completed` can be delivered out of order. The concurrency group runs one event at a time for a commit and check name, and the action refuses to replace a finished comment with an older event.

The job `if` drops events the action would skip. The action checks the same branch and app slug again.

When the repository has more than one Worker, or it also uses Cloudflare Pages, set `check-name`.

```yaml
- uses: ss49919201/cf-workers-deploy-comment@v1
  with:
    check-name: '^Workers Builds:'
```

## Inputs

| Name | Default | Description |
| --- | --- | --- |
| `github-token` | `${{ github.token }}` | Token that reads pull requests and writes comments. |
| `branch` | The repository default branch | Production branch. Compared with `check_suite.head_branch`. |
| `app-slug` | `cloudflare-workers-and-pages` | Substring that must appear in `check_run.app.slug`. An empty value matches every slug. |
| `check-name` | empty | Regular expression tested against `check_run.name`. Empty matches every name. |
| `comment-mode` | `update` | `update` edits one comment per check name. `create` posts a new comment each time. |
| `header` | `Production deploy` | Heading text. The icon is chosen from the check conclusion. |

## Outputs

| Name | Description |
| --- | --- |
| `pr-number` | Pull request that received the comment. Empty when the action skips. |
| `comment-id` | Comment that was created or updated. Empty when the action skips. |
| `skipped` | Why the action did nothing. Empty when a comment was written. |

`skipped` is one of `branch`, `app-slug`, `check-name`, `direct-push`, or `stale-event`. A missing `check_run`, a bad `comment-mode`, or a `check-name` that is not a valid regular expression fails the step.

## Checks observed on 9 December 2026

These rows are the check runs on the latest `main` commit of each repository.

### rss-reader

Commit `e812e258fe329dd5a8777b1087bb9b02ae8586a0`. Workers Builds is connected. Both rows come from the GitHub App Cloudflare Workers and Pages. They share one build id and use two check run ids.

| name | app.slug | status | conclusion |
| --- | --- | --- | --- |
| `Workers Builds: rss-reader` | `cloudflare-workers-and-pages` | `completed` | `success` |
| `Workers Builds: rss-reader` | `cloudflare-workers-and-pages` | `in_progress` | none |

### blog

Commit `f9105019a52532bf178e278eeda5c71a66aafacc`. The Checks API returned no check runs. The repository has no `.github/workflows` directory. An earlier commit added Wrangler config, and this `main` commit still has no Workers Builds check. blog is not connected to Workers Builds.

## Which slug to match

The default `app-slug` is the slug from the rss-reader checks, `cloudflare-workers-and-pages`.

The shorter substring `cloudflare` also matches that slug. It matches any other app slug that contains `cloudflare`. One example is a slug such as `acme-cloudflare-bot`. On the rss-reader commit, the only checks were the two Workers Builds rows, so the shorter substring matched nothing else there.

The Cloudflare Workers and Pages app also reports Cloudflare Pages. Pages checks use the same slug. The check name is what separates them. The observed Workers name is `Workers Builds: rss-reader`. `check-name: '^Workers Builds:'` matches that name.

## How it works

1. The workflow runs when a check run is `created` or `completed`.
2. The action compares `check_suite.head_branch` with `branch`, requires `app.slug` to contain `app-slug`, and applies `check-name` when it is set.
3. It loads pull requests for `check_run.head_sha` from `GET /repos/{owner}/{repo}/commits/{sha}/pulls`. GitHub returns at most 30 pull requests. The lookup works for a merge commit, a squash commit, and a rebase.
4. It prefers a pull request with `merged_at` set and `merge_commit_sha` equal to that SHA. Otherwise it uses the first merged pull request. If none are merged, it skips. That is a direct push.
5. It writes an issue comment with the `GITHUB_TOKEN`. The first line is a hidden marker, `<!-- workers-deploy-comment name="..." run-id="..." status="..." external-id="..." -->`. The name and build id are `encodeURIComponent` values.
6. In `update` mode it pages through every pull request comment and edits the newest marker for the same check name. It leaves that comment in place when the marker is already `completed` for this run id or the same build id, and this event is not completed. In `create` mode it always posts a new comment.

The heading icon depends on the check. Before `status` is `completed`, the icon is 🟡. After that, the icon follows `conclusion`.

| conclusion | icon |
| --- | --- |
| `success` | ✅ |
| `failure` | ❌ |
| `cancelled`, `neutral` | ⚪ |
| `timed_out` | ⏱️ |
| `skipped` | ⏭️ |
| `action_required` | ⚠️ |
| anything else | ❔ |

The table under the heading shows the first 7 characters of the commit SHA, the build link from `details_url`, and the start and finish times.

## Token

The action uses the built-in `GITHUB_TOKEN` only. It does not call the Cloudflare API and it does not read another secret. Grant `pull-requests: write` so the token can create and update the comment. The sample also grants `contents: read`. The sample job does not check out the repository. GitHub runs this action on Node.js 24 from the committed `dist/index.js`.

## Troubleshooting

### The workflow never runs

`check_run` workflows are loaded from the default branch only. A copy that exists only on a feature branch receives no check runs. Merge the workflow to the default branch, then merge a pull request so Workers Builds runs on that branch.

### The comment request returns 403

`permissions.pull-requests` has to be `write`. `read` can list the pull request and cannot write the comment.

### A different check starts this workflow

`check_run` is delivered for every check in the repository, including GitHub Actions jobs. Keep the job `if`, and keep `app-slug` at `cloudflare-workers-and-pages`, so a slug of `github-actions` does nothing. Add `check-name` when several checks share the Cloudflare app.

### A push to the default branch does not comment

The action comments only when the SHA belongs to a merged pull request. A direct push sets `skipped` to `direct-push`.

### A finished comment flips back to pending

Workers Builds on rss-reader kept an `in_progress` check run and posted a second `completed` check run for the same build id. The guard treats a non-completed event as stale when the existing comment is already `completed` for that run id or that build id.

## Screenshot

<!-- SCREENSHOT: replace this block with a screenshot of a real production comment after the end-to-end check. -->

Placeholder. After the end-to-end check, replace this paragraph with a screenshot of a real production deploy comment.

## End-to-end checklist

Run this on a repository that Workers Builds already deploys, such as `ss49919201/rss-reader`. Merging there deploys production. Skip this checklist until you intend to deploy.

1. Add the workflow to the default branch. Pin `uses` to a commit SHA until you publish the `v1` tag.
2. Merge a pull request whose production build succeeds. The `created` event should post one comment whose heading starts with 🟡. The `completed` event should edit that comment in place and change the heading to ✅.
3. Merge a pull request whose production build fails on purpose. The comment should show ❌.
4. Run a check on a branch other than the production branch, and run a check whose app slug is not Cloudflare. Confirm `skipped` is set and no deploy comment appears.
5. Replace the screenshot placeholder with a capture of the comment from step 2.

Publishing `v1.0.0`, the moving `v1` tag, a GitHub release, and the Marketplace listing come after this checklist.
