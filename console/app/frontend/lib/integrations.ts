const PROVIDER_NAMES: Record<string, string> = {
  slack: 'Slack',
  pagerduty: 'PagerDuty',
  email: 'Email',
  factory: 'Factory',
}

export function providerName(provider: string): string {
  return PROVIDER_NAMES[provider] ?? provider
}
