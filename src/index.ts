import * as core from '@actions/core'
import * as github from '@actions/github'
import { readRawInputs, run } from './main'

async function main(): Promise<void> {
  const token = core.getInput('github-token', { trimWhitespace: false })
  await run({
    github: github.getOctokit(token),
    context: github.context,
    core,
    inputs: readRawInputs(core.getInput),
  })
}

main().catch((error: unknown) => {
  const message = error instanceof Error ? error.message : String(error)
  core.setFailed(message)
})
