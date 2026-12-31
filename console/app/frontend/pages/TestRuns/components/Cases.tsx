import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { caseKey, type TestCase } from '@/lib/testRuns'
import { cn } from '@/lib/utils'
import { CaseDialog } from './CaseDialog'
import { Screenshot } from './Screenshot'

const WIDE = 'hidden md:table-cell'
const FIRST = 5

export function Cases({ title, cases, empty }: { title: string; cases: TestCase[]; empty?: string }) {
  const [all, setAll] = useState(false)
  // The key and not the place, because a refresh can put another case before the open one.
  const [openKey, setOpenKey] = useState<string | null>(null)
  const open = cases.findIndex(found => caseKey(found) === openKey)
  const shown = all ? cases : cases.slice(0, FIRST)
  return (
    <section className="space-y-2" aria-label={title}>
      <h2 className="text-sm font-semibold">{title}</h2>
      {cases.length === 0 ? <p className="text-sm text-muted-foreground">{empty}</p> : (
        <>
          <p className="text-xs text-muted-foreground">Click a case to see its screenshot and its error.</p>
          <div className="border">
            <Table aria-label={title}>
              <TableHeader>
                <TableRow>
                  <TableHead>Case</TableHead>
                  <TableHead className={cn(WIDE, 'text-right')}>Part</TableHead>
                  <TableHead>Error</TableHead>
                  <TableHead className={WIDE}>Screenshot</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {shown.map(found => (
                  <TableRow key={caseKey(found)} data-case={found.case_id || found.title}
                    className="cursor-pointer" onClick={() => setOpenKey(caseKey(found))}>
                    <TableCell className="max-w-[10rem] align-top whitespace-normal md:max-w-[24rem]">
                      <button type="button" className="line-clamp-2 text-left font-medium break-words hover:underline" title={found.title}>
                        {found.title}
                      </button>
                      <div className="font-mono text-xs break-all text-muted-foreground">{[found.case_id, found.spec].filter(Boolean).join(' · ')}</div>
                    </TableCell>
                    <TableCell className={cn(WIDE, 'align-top text-right font-mono')}>{found.batch}</TableCell>
                    <TableCell className="align-top whitespace-normal">
                      <div className="line-clamp-3 font-mono text-xs break-words whitespace-pre-wrap">{found.error}</div>
                    </TableCell>
                    <TableCell className={cn(WIDE, 'w-28 align-top')}>
                      <Screenshot src={found.screenshot} alt="" className="h-14 w-24" />
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
          {cases.length > FIRST && !all && <Button variant="outline" onClick={() => setAll(true)}>Show all {cases.length}</Button>}
        </>
      )}
      <CaseDialog title={title} cases={cases} open={open < 0 ? null : open} onOpen={index => setOpenKey(index === null ? null : caseKey(cases[index]))} />
    </section>
  )
}
