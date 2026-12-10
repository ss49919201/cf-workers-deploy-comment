# cf-workers-deploy-comment

Comment on results of Cloudflare Workers deployment build in pull request.

## Go prototype

`wdc` is a prototype of a single Go binary. It is not a release build, and it does not replace the JavaScript action.

`wdc from-check-run` reads the `check_run` payload at `GITHUB_EVENT_PATH`. It needs `GITHUB_TOKEN`. It does not call Cloudflare.

`wdc wait --worker <name-or-tag> --sha <commit> --timeout 15m` polls the Workers Builds API, comments, and exits non-zero unless the build outcome is `success`. It needs `CLOUDFLARE_API_TOKEN`, `CLOUDFLARE_ACCOUNT_ID`, `GITHUB_TOKEN`, and `GITHUB_REPOSITORY`. Set `--branch` when the commit was built on more than one branch. An empty `--branch` is an error in that case.

Both commands write the same hidden marker as the JavaScript action:

```text
<!-- workers-deploy-comment name="..." run-id="..." status="..." external-id="..." -->
```

`comment-mode` is `update` or `create`. In `update` mode a finished comment is left in place when a later event for the same run id or external id is still pending.

