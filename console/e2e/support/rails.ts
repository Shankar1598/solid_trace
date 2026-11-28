import { execFileSync } from 'node:child_process'
import { resolve } from 'node:path'

export const INGEST_URL = process.env.E2E_INGEST_URL ?? 'http://localhost:4000'
export const consoleDir = resolve(__dirname, '../..')

/** Runs Ruby in the dev Console and answers what it prints. */
export const rails = (code: string) => execFileSync('mise', ['exec', '--', 'bin/rails', 'runner', code], {
  cwd: consoleDir, stdio: 'pipe', timeout: 120_000,
}).toString().trim()
