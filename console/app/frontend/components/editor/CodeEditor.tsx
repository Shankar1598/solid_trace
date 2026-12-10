import { useEffect, useRef } from 'react'
import { acceptCompletion, autocompletion, closeBrackets, closeBracketsKeymap, closeCompletion } from '@codemirror/autocomplete'
import { defaultKeymap, history, historyKeymap } from '@codemirror/commands'
import { PostgreSQL, sql } from '@codemirror/lang-sql'
import { bracketMatching, syntaxHighlighting } from '@codemirror/language'
import { setDiagnostics } from '@codemirror/lint'
import { Annotation, Compartment, EditorState, Prec } from '@codemirror/state'
import { EditorView, highlightSpecialChars, keymap, placeholder, tooltips } from '@codemirror/view'
import type { QueryEditorProps } from '../QueryEditor'
import { useShortcut } from '../useShortcut'
import { LINE_HEIGHT, PADDING_Y } from './size'
import { diagnostics, highlightStyle, optionClass, queryLanguage, querySource } from './queryLanguage'

const external = Annotation.define<boolean>()

function contentAttributes(label: string, describedBy: string | undefined) {
  return EditorView.contentAttributes.of({ 'aria-label': label, ...(describedBy ? { 'aria-describedby': describedBy } : {}) })
}

export default function CodeEditor(props: QueryEditorProps) {
  const host = useRef<HTMLDivElement>(null)
  const view = useRef<EditorView | null>(null)
  const latest = useRef(props)
  latest.current = props
  const attributes = useRef(new Compartment())

  useEffect(() => {
    const { value, language, label, placeholder: hint, maxLines, minLines = 2, describedBy, readOnly = false } = latest.current
    const runQuery = (v: EditorView) => {
      closeCompletion(v)
      latest.current.onRun?.()
      return true
    }
    const editor = new EditorView({
      parent: host.current!,
      state: EditorState.create({
        doc: value,
        extensions: [
          Prec.highest(keymap.of([
            { key: 'Mod-Enter', run: runQuery },
            { mac: 'Ctrl-Enter', run: runQuery },
          ])),
          keymap.of([
            { key: 'Escape', run: v => { v.contentDOM.blur(); return true } },
            { key: 'Tab', run: acceptCompletion },
            ...closeBracketsKeymap,
            ...historyKeymap,
            ...defaultKeymap,
          ]),
          history(),
          closeBrackets(),
          bracketMatching(),
          highlightSpecialChars(),
          EditorView.lineWrapping,
          language === 'sql' ? sql({ dialect: PostgreSQL, upperCaseKeywords: true }) : language === 'query' ? queryLanguage : [],
          syntaxHighlighting(highlightStyle),
          language === 'vrl' ? [] : autocompletion({
            icons: false,
            optionClass: language === 'query' ? optionClass : undefined,
            override: language === 'query' ? [querySource(() => latest.current.completions ?? { fields: [] })] : undefined,
          }),
          EditorState.readOnly.of(readOnly),
          tooltips({ parent: document.body }),
          hint ? placeholder(hint) : [],
          attributes.current.of(contentAttributes(label, describedBy)),
          EditorView.updateListener.of(update => {
            if (update.docChanged && !update.transactions.some(t => t.annotation(external))) {
              latest.current.onChange(update.state.doc.toString())
            }
          }),
          editorTheme(maxLines, minLines),
        ],
      }),
    })
    view.current = editor
    if (latest.current.autoFocus) {
      editor.focus()
      editor.dispatch({ selection: { anchor: editor.state.doc.length } })
    }
    return () => {
      editor.destroy()
      view.current = null
    }
  }, [])

  useShortcut(props.focusShortcut ?? 'focus-query', props.focusShortcut ? () => {
    const editor = view.current
    if (!editor) return false
    editor.focus()
    editor.dispatch({ selection: { anchor: editor.state.doc.length } })
  } : null)

  useEffect(() => {
    const editor = view.current
    if (!editor || editor.state.doc.toString() === props.value) return
    editor.dispatch({ changes: { from: 0, to: editor.state.doc.length, insert: props.value }, annotations: external.of(true) })
  }, [props.value])

  useEffect(() => {
    view.current?.dispatch({ effects: attributes.current.reconfigure(contentAttributes(props.label, props.describedBy)) })
  }, [props.label, props.describedBy])

  useEffect(() => {
    const editor = view.current
    if (!editor) return
    const length = editor.state.doc.length
    const marks = (props.marks ?? []).map(m => ({ ...m, from: Math.min(m.from, length), to: Math.min(m.to, length) }))
    editor.dispatch(setDiagnostics(editor.state, [...diagnostics(editor.state.doc.toString(), props.problems ?? []), ...marks]))
  }, [props.problems, props.marks])

  return <div ref={host} className="min-w-0" />
}

function editorTheme(maxLines: number, minLines: number) {
  return EditorView.theme({
    '&': {
      backgroundColor: 'transparent',
      color: 'var(--foreground)',
      fontSize: '12px',
    },
    '&.cm-focused': { outline: 'none' },
    '.cm-scroller': {
      fontFamily: 'inherit',
      lineHeight: `${LINE_HEIGHT}px`,
      maxHeight: `${maxLines * LINE_HEIGHT + 2 * PADDING_Y}px`,
      overflow: 'auto',
    },
    '.cm-content': {
      padding: `${PADDING_Y}px 0`,
      minHeight: `${minLines * LINE_HEIGHT + 2 * PADDING_Y}px`,
      caretColor: 'var(--foreground)',
    },
    '.cm-line': { padding: '0 8px', color: 'inherit !important' },
    '.cm-placeholder': { color: 'var(--muted-foreground)' },
    '.cm-cursor': { borderLeftColor: 'var(--foreground)' },
    '&.cm-focused .cm-matchingBracket': { backgroundColor: 'var(--accent)', outline: '1px solid var(--ring)' },
    '.cm-nonmatchingBracket': { color: 'var(--destructive)' },
    '.cm-lintRange-error': {
      backgroundImage: 'none',
      textDecoration: 'underline wavy var(--destructive)',
      textDecorationSkipInk: 'none',
      textUnderlineOffset: '3px',
    },
    '.cm-lintRange-warning': {
      backgroundImage: 'none',
      textDecoration: 'underline wavy var(--warning)',
      textDecorationSkipInk: 'none',
      textUnderlineOffset: '3px',
    },
    '.cm-tooltip': {
      fontFamily: 'var(--font-mono)',
      backgroundColor: 'var(--popover)',
      color: 'var(--popover-foreground)',
      border: '1px solid var(--border)',
      boxShadow: '0 4px 12px rgb(0 0 0 / 0.15)',
      fontSize: '12px',
    },
    '.cm-tooltip.cm-tooltip-autocomplete > ul': {
      fontFamily: 'inherit',
      maxHeight: '16rem',
      maxWidth: 'min(32rem, calc(100vw - 1rem))',
      minWidth: '14rem',
    },
    '.cm-tooltip.cm-tooltip-autocomplete > ul > li': { display: 'flex', padding: '2px 8px', lineHeight: '18px' },
    '.cm-tooltip-autocomplete ul li[aria-selected]': { backgroundColor: 'var(--accent)', color: 'var(--accent-foreground)' },
    '.cm-tooltip-autocomplete ul completion-section': {
      padding: '4px 8px 2px',
      borderBottom: 'none',
      color: 'var(--muted-foreground)',
      fontSize: '11px',
      opacity: '1',
    },
    '.cm-completionLabel': { color: 'inherit' },
    '.cm-completionMatchedText': { textDecoration: 'none', fontWeight: '700' },
    '.cm-completionDetail': { fontStyle: 'normal', color: 'var(--muted-foreground)', whiteSpace: 'pre' },
    '.cm-st-call .cm-completionDetail': { marginLeft: '0' },
    '.cm-st-form .cm-completionDetail': { marginLeft: '1ch' },
    '.cm-st-typed .cm-completionDetail': { marginLeft: 'auto', paddingLeft: '2ch' },
    '.cm-tooltip.cm-completionInfo': { padding: '4px 8px', maxWidth: '18rem' },
    '.cm-diagnostic': { padding: '4px 8px', fontFamily: 'inherit' },
    '.cm-diagnostic-error': { borderLeft: '3px solid var(--destructive)' },
    '.cm-diagnostic-warning': { borderLeft: '3px solid var(--warning)' },
  })
}
