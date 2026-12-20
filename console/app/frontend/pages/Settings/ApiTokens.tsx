import SettingsLayout from '@/components/layouts/SettingsLayout'
import { PageHeader } from '@/components/PageHeader'
import { ApiTokens, type ApiTokensProps } from './components/ApiTokens'
import { McpSignIn } from './components/McpSignIn'

export default function SettingsApiTokens(props: ApiTokensProps & { browser_sign_in_note: string | null }) {
  return (
    <SettingsLayout>
      <PageHeader title="API tokens & MCP" description="How Claude Code, Cursor and other MCP clients act as you through SolidTrace's MCP server." />
      <div className="space-y-6">
        <McpSignIn mcpUrl={props.mcp_url} note={props.browser_sign_in_note} />
        <ApiTokens {...props} reload="api_tokens" />
      </div>
    </SettingsLayout>
  )
}
