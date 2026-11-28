import { Link, usePage } from '@inertiajs/react'
import { writerRunPath, writerText, type MemoryWriter } from '@/lib/factoryMemory'
import type { SharedProps } from '@/types'

/** The writer of a Factory memory version: a link to the Run's page, or the person's name. */
export function MemoryWriterLink({ writer }: { writer: MemoryWriter }) {
  const { current_org } = usePage<SharedProps>().props
  const runPath = writerRunPath(current_org?.slug ?? '', writer)
  return runPath
    ? <Link href={runPath} className="font-mono text-xs underline underline-offset-2" data-writer="run">{writerText(writer)}</Link>
    : <span data-writer="person">{writerText(writer)}</span>
}
