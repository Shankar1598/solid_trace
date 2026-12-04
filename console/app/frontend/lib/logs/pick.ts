import { editableText, type ChipValue } from './builder'
import { BUILT_IN_FIELDS, type FieldInfo } from './columns'

export interface PickOption {
  value: string
  label?: string
  text?: string
  hint?: string
  group?: string
  disabled?: boolean
}

export function narrow<T extends PickOption>(options: T[], typed: string): T[] {
  const t = typed.trim().toLowerCase()
  if (t === '') return options
  const groups = [...new Set(options.map(o => o.group))]
  return options
    .map((o, i) => ({ o, i, text: (o.text ?? o.value).toLowerCase() }))
    .filter(e => e.text.includes(t))
    .sort((a, b) =>
      groups.indexOf(a.o.group) - groups.indexOf(b.o.group) ||
      Number(!a.text.startsWith(t)) - Number(!b.text.startsWith(t)) ||
      a.i - b.i)
    .map(e => e.o)
}

export function fieldOptions(fields: FieldInfo[], prefer?: { types: string[]; group: string }): PickOption[] {
  const named = fields.filter(f => f.name !== 'time')
  const option = (f: FieldInfo, group: string): PickOption => ({ value: f.name, hint: f.type, group })
  if (prefer) {
    return [
      ...named.filter(f => prefer.types.includes(f.type)).map(f => option(f, prefer.group)),
      ...named.filter(f => !prefer.types.includes(f.type)).map(f => option(f, 'Other Fields')),
    ]
  }
  const builtIn = BUILT_IN_FIELDS as readonly string[]
  return named.map(f => option(f, builtIn.includes(f.name) ? 'Built-in' : 'Attributes'))
}

export function valueOptions(values: ChipValue[], asText: boolean): PickOption[] {
  return values.map(v => ({
    value: asText ? String(v) : editableText(v),
    hint: typeof v === 'boolean' ? 'bool' : typeof v,
  }))
}

export function listParts(text: string): string[] {
  return text.split(',').map(p => p.trim()).filter(p => p !== '')
}

export function listFragment(text: string, known: string[]): string {
  if (text.trimEnd().endsWith(',')) return ''
  const last = listParts(text).at(-1) ?? ''
  return known.includes(last) ? '' : last
}

export function toggleListValue(text: string, value: string, known: string[]): string {
  const parts = listParts(text)
  if (parts.includes(value)) return parts.filter(p => p !== value).join(', ')
  const fragment = listFragment(text, known)
  const kept = fragment === '' ? parts : parts.slice(0, -1)
  return [...kept, value].join(', ')
}
