export enum MessageSyncStatus {
  Ready = 'ready',
  Resetting = 'resetting',
  Reconciling = 'reconciling',
  Forbidden = 'forbidden',
}
export enum OutgoingState {
  Queued = 'queued',
  Sending = 'sending',
  Accepted = 'accepted',
  NeedsConfirmation = 'needs_confirmation',
  Committed = 'committed',
  Failed = 'failed',
}
export enum MessageSyncResultCode {
  InvalidCheckpoint = 2410,
  AccessChanged = 2411,
  EpochChanged = 2412,
  NotFound = 2404,
  PermissionDenied = 2703,
}
export const messageLimits = {
  notificationBatchMs: 100,
  historyPageSize: 100,
  openingPageSize: 50,
  backwardPageBudget: 4,
  syncPageBudget: 8,
  reconcileBatchSize: 100,
  tailPageBudget: 4,
  syncConcurrency: 4,
  commandRetryWindowMs: 15 * 60 * 1000,
  commandRetryDelayMs: 5000,
  sequenceKeyWidth: 20,
} as const
