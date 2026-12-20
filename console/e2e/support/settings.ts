import { expect } from '@playwright/test'
import { rails } from './rails'

// The options that left the Settings pages change through PR A's MCP tools,
// as an admin's Claude changes them. A flow makes an API token with the mcp
// scope for one Organization (a fixture), and revokes it in afterAll.

export function issueMcpToken(email: string, org: string, name: string): string {
  return rails(`
    print ApiToken.issue!(user: User.find_by!(email: ${JSON.stringify(email)}), name: ${JSON.stringify(name)},
      scopes: [ Oauth::Scopes::MCP ], organization_id: Organization.find_by!(slug: ${JSON.stringify(org)}).id).last
  `).split('\n').pop()!
}

export function revokeTokens(name: string) {
  rails(`ApiToken.where(name: ${JSON.stringify(name)}).delete_all`)
}

export interface ToolAnswer {
  error: boolean
  text: string
  json: Record<string, unknown> | null
}

export async function callTool(baseURL: string, secret: string, name: string, args: Record<string, unknown>): Promise<ToolAnswer> {
  const answer = await fetch(`${new URL(baseURL).origin}/mcp`, {
    method: 'POST',
    headers: { Accept: 'application/json, text/event-stream', 'Content-Type': 'application/json', Authorization: `Bearer ${secret}` },
    body: JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'tools/call', params: { name, arguments: args } }),
  })
  expect(answer.status, `POST /mcp ${name}`).toBe(200)
  const body = await answer.json()
  const text: string = body.result.content.map((part: { text: string }) => part.text).join('\n')
  let json: Record<string, unknown> | null = null
  try { json = JSON.parse(text.split('\nConsole: ')[0]) } catch { json = null }
  return { error: body.result.isError === true, text, json }
}

export async function setSetting(baseURL: string, secret: string, key: string, value: unknown, confirmed = false) {
  const answer = await callTool(baseURL, secret, 'update_setting', { key, value, ...(confirmed ? { confirmed: true } : {}) })
  expect(answer.error, answer.text).toBe(false)
  return answer
}
