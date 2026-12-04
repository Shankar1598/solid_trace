export interface OtherToolEstimate {
  key: string
  name: string
  plan: string
  url: string
  monthly_usd: number
  beyond_list?: boolean
  compression?: { ratio: number; measured: boolean }
}

export interface OverviewOtherTools {
  checked_on: string
  volume: { days: number; seconds: number; scaled: boolean; logs: number; bytes: number; bytes_on_wire: number }
  tools: OtherToolEstimate[]
  egress: Omit<OtherToolEstimate, 'key' | 'beyond_list'>
  apm: (OtherToolEstimate & { checked_on: string; per_host_usd: number; volume: { spans: number; bytes: number; hosts: number } }) | null
}

const dollars = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', maximumFractionDigits: 0 })
const cents = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', minimumFractionDigits: 2 })

export function checkedText(day: string): string {
  return new Intl.DateTimeFormat('en', { year: 'numeric', month: 'short', day: 'numeric', timeZone: 'UTC' }).format(new Date(`${day}T00:00:00Z`))
}

export function usdText(amount: number): string {
  return (amount >= 100 ? dollars : cents).format(amount)
}
