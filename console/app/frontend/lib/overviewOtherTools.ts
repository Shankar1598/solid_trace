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
