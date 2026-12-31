export enum RequestStatus {
  Pending = 0,
  Accepted = 1,
  Rejected = 2,
  Canceled = 3,
  Expired = 4,
}

type Request = { status: number; expires_ts: number }
export function isPendingRequest(request: Request, now = Date.now()): boolean {
  return (
    request.status === RequestStatus.Pending && (!request.expires_ts || request.expires_ts > now)
  )
}
export function requestStatusLabel(request: Request, pendingLabel = '等待验证'): string {
  if (request.status === RequestStatus.Pending)
    return isPendingRequest(request) ? pendingLabel : '已过期'
  return (
    (
      {
        [RequestStatus.Accepted]: '已同意',
        [RequestStatus.Rejected]: '已拒绝',
        [RequestStatus.Canceled]: '已撤销',
        [RequestStatus.Expired]: '已过期',
      } as Record<number, string>
    )[request.status] || '已处理'
  )
}
