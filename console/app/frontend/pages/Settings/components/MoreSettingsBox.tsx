import { Copy } from 'lucide-react'
import { copyText } from '@/components/copyText'
import { Button } from '@/components/ui/button'

export interface SettingRow {
  key: string
  description: string
  type: 'integer' | 'string' | 'string_list' | 'boolean' | 'secret'
  value?: string | number | boolean | string[] | null
  secret_state?: 'set' | 'unset' | 'unreadable'
}

export interface MoreSettings {
  rows: SettingRow[]
  prompt: string
}

const SECRET_TEXT = { set: 'Set', unset: 'Not set', unreadable: 'Unreadable' }

function Value({ row }: { row: SettingRow }) {
  if (row.type === 'secret') return <>{SECRET_TEXT[row.secret_state ?? 'unset']}</>
  const { value } = row
  if (value === null || value === undefined || value === '') return <>Not set</>
  if (typeof value === 'boolean') return <>{value ? 'On' : 'Off'}</>
  if (Array.isArray(value)) {
    if (value.length === 0) return <>None</>
    return <>{value.map(line => <span key={line} className="block break-all font-mono">{line}</span>)}</>
  }
  return <span className="break-all font-mono">{value}</span>
}

export function MoreSettingsBox({ rows, prompt }: MoreSettings) {
  return (
    <section data-section="more-settings" className="mt-6 space-y-4 border-t pt-6">
      <div className="space-y-1">
        <h2 className="text-sm font-semibold">More settings</h2>
        <p className="text-xs text-muted-foreground">
          These settings have no form here. Ask your Claude to change one. The values are read-only.
        </p>
      </div>
      <ul className="divide-y border">
        {rows.map(row => (
          <li key={row.key} data-setting={row.key} className="grid gap-x-4 gap-y-1 px-3 py-2 text-sm sm:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
            <div className="min-w-0 space-y-1">
              <p className="break-all font-mono text-xs">{row.key}</p>
              <p className="text-xs text-muted-foreground">{row.description}</p>
            </div>
            <div className="min-w-0">
              <Value row={row} />
            </div>
          </li>
        ))}
      </ul>
      <div className="space-y-2">
        <p className="text-sm font-medium">Ask your Claude:</p>
        <div className="flex items-start border bg-muted/40">
          <p className="min-w-0 flex-1 break-words p-3 text-sm leading-6">{prompt}</p>
          <Button variant="outline" size="sm" className="m-1.5 shrink-0" onClick={() => copyText(prompt, 'Prompt')}>
            <Copy /> Copy prompt
          </Button>
        </div>
      </div>
    </section>
  )
}
