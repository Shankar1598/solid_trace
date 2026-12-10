// A test's title must not hold these values: Playwright lists the tests in
// its main process (worker 0's values) and finds each one in its worker by
// its title.
export interface Identity {
  org: string
  project: string
  admin: { email: string; password: string }
  member: { email: string; password: string }
  adminState: string
}

export function identity(worker: number): Identity {
  const suffix = worker === 0 ? '' : `-w${worker}`
  return {
    org: `solid-trace-org${suffix}`,
    project: `solid-trace-project${suffix}`,
    admin: { email: `admin${suffix}@solidtrace.local`, password: 'password123' },
    member: { email: `member${suffix}@solidtrace.local`, password: 'password123' },
    adminState: `tmp/playwright-auth/admin${suffix}.json`,
  }
}

const mine = identity(Number(process.env.TEST_PARALLEL_INDEX ?? 0))

export const ADMIN = mine.admin
export const MEMBER = mine.member
export const ORG = mine.org
export const PROJECT = mine.project
export const ADMIN_STATE = mine.adminState
export const logsPath = (query = '') => `/${ORG}/projects/${PROJECT}/logs${query}`
