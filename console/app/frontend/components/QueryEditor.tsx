import { Component, Suspense, lazy, useEffect, useRef, type ReactNode } from 'react'
import type { ProgramMark } from '@/lib/logTransform/program'
import type { QueryProblem } from '@/lib/logs/api'
import type { CompletionSources } from '@/lib/logs/completions'
import type { ShortcutId } from '@/lib/shortcuts'
import { cn } from '@/lib/utils'
import { LINE_HEIGHT, PADDING_Y } from './editor/size'
import { useShortcut } from './useShortcut'

const CodeEditor = lazy(() => import('./editor/CodeEditor'))

export interface QueryEditorProps {
  value: string
  onChange: (value: string) => void
  onRun?: () => void
  language: 'query' | 'sql' | 'vrl'
  label: string
  placeholder?: string
  problems?: QueryProblem[]
  marks?: ProgramMark[]
  completions?: CompletionSources
  maxLines: number
  minLines?: number
  readOnly?: boolean
  autoFocus?: boolean
  focusShortcut?: ShortcutId
  describedBy?: string
  className?: string
}

export function QueryEditor(props: QueryEditorProps) {
  const invalid = (props.problems?.length ?? 0) > 0 || (props.marks ?? []).some(m => m.severity === 'error')
  return (
    <div
      data-invalid={invalid || undefined}
      className={cn(
        'border bg-background font-mono text-[12px] focus-within:ring-1 focus-within:ring-primary',
        invalid && 'border-destructive',
        props.className,
      )}
    >
      <Unloaded fallback={<PlainEditor {...props} />}>
        <Suspense fallback={<Loading {...props} />}>
          <CodeEditor {...props} />
        </Suspense>
      </Unloaded>
    </div>
  )
}

class Unloaded extends Component<{ fallback: ReactNode; children: ReactNode }, { failed: boolean }> {
  state = { failed: false }

  static getDerivedStateFromError() {
    return { failed: true }
  }

  render() {
    return this.state.failed ? this.props.fallback : this.props.children
  }
}

function PlainEditor({ value, onChange, onRun, label, placeholder, maxLines, minLines = 2, autoFocus, focusShortcut, describedBy, readOnly }: QueryEditorProps) {
  const box = useRef<HTMLTextAreaElement>(null)
  const focusAtEnd = () => {
    if (!box.current) return false
    box.current.focus()
    box.current.setSelectionRange(box.current.value.length, box.current.value.length)
  }
  useEffect(() => {
    if (autoFocus) focusAtEnd()
  }, [])
  useShortcut(focusShortcut ?? 'focus-query', focusShortcut ? focusAtEnd : null)
  return (
    <textarea
      ref={box}
      value={value}
      spellCheck={false}
      onChange={e => onChange(e.target.value)}
      onKeyDown={e => {
        if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
          e.preventDefault()
          onRun?.()
        } else if (e.key === 'Escape') {
          e.currentTarget.blur()
        }
      }}
      aria-label={label}
      aria-describedby={describedBy}
      readOnly={readOnly}
      placeholder={placeholder}
      className="block w-full resize-none bg-transparent px-2 font-[inherit] outline-none [field-sizing:content] placeholder:text-muted-foreground"
      style={{
        lineHeight: `${LINE_HEIGHT}px`,
        paddingTop: PADDING_Y,
        paddingBottom: PADDING_Y,
        minHeight: minLines * LINE_HEIGHT + 2 * PADDING_Y,
        maxHeight: maxLines * LINE_HEIGHT + 2 * PADDING_Y,
      }}
    />
  )
}

function Loading({ value, placeholder, maxLines, minLines = 2 }: QueryEditorProps) {
  return (
    <pre
      aria-hidden
      className={cn('overflow-hidden px-2 font-[inherit] break-words whitespace-pre-wrap', value === '' && 'text-muted-foreground')}
      style={{
        lineHeight: `${LINE_HEIGHT}px`,
        paddingTop: PADDING_Y,
        paddingBottom: PADDING_Y,
        minHeight: minLines * LINE_HEIGHT + 2 * PADDING_Y,
        maxHeight: maxLines * LINE_HEIGHT + 2 * PADDING_Y,
      }}
    >
      {value === '' ? placeholder : value}
    </pre>
  )
}
