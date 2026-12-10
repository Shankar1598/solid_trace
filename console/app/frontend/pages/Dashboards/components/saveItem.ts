import { router } from '@inertiajs/react'

export function saveItem({ orgSlug, dashboardId, id, search, data, onSuccess, onError, onFinish }: {
  orgSlug: string
  dashboardId: number
  id: number | null
  search: string
  data: Parameters<typeof router.post>[1]
  onSuccess: () => void
  onError: (errors: Record<string, string>) => void
  onFinish: () => void
}) {
  const visit = { preserveScroll: true, preserveState: true, onSuccess, onError, onFinish }
  if (id !== null) router.patch(`/${orgSlug}/dashboards/${dashboardId}/charts/${id}${search}`, data, visit)
  else router.post(`/${orgSlug}/dashboards/${dashboardId}/charts${search}`, data, visit)
}
