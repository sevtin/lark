import type { pb_history } from '../api/contracts'
import type { Message, PendingMessage } from './chat'
import type { MessageSyncStatus, OutgoingState } from './message-policy'
import type { SequenceRange } from './message-ranges'

export interface MessageSyncState {
  key: string[]
  uid: string
  convID: string
  convType: number
  epoch: string
  fingerprint: string
  token: string
  cursor: string
  eventSeq: string
  lower: string
  head: string
  syncRequested: number
  syncCompleted: number
  requestGeneration: number
  status: MessageSyncStatus
  needsAccessCheck?: boolean
  reconcileAfter?: string
  reconcileUpper?: string
}
export interface OutgoingCommand {
  key: string[]
  uid: string
  convID: string
  pending?: PendingMessage
  operation: string
  request: Record<string, unknown>
  epoch: string
  deadline?: number
  lastAttempt?: number
  nextRetry: number
  attempts: number
  state: OutgoingState
  resultSeq?: string
}
export interface LocalHistoryPage {
  items: Message[]
  // Physical scan bounds exclude auxiliary recall-origin records.
  range: SequenceRange | null
  // Known fragment or confirmed empty boundary, rather than an unknown result.
  confirmed: boolean
  // The retained window has no holes in this same read transaction.
  windowCovered: boolean
  nextSeq: string
  hasMore: boolean
  gap: boolean
}

export interface LocalMessageRecord {
  seq: string
  message?: Message
  availability: pb_history.MessageAvailability
  needsReconcile: boolean
  personalDeleted?: boolean
}
export interface MessageAuditSnapshot {
  state?: MessageSyncState
  holes: SequenceRange[]
  records: LocalMessageRecord[]
}

// All changes in one apply operation commit with their coverage and cursor.
export interface MessageApplyOptions {
  coverage?: pb_history.CoveredRange
  invalidated?: pb_history.CoveredRange
  token?: string
  cursor?: string
  completed?: number
  initialize?: boolean
  reconcileAfter?: string
}

/** Persistence required by message synchronization and outgoing recovery. */
export interface MessageStore {
  readonly uid: string
  readonly owner: string
  state(convID: string): Promise<MessageSyncState | undefined>
  request(convID: string, convType: number): Promise<void>
  states(): Promise<MessageSyncState[]>
  holes(convID: string): Promise<SequenceRange[]>
  messages(convID: string, before?: string, limit?: number): Promise<Message[]>
  // Restore the newest cached visible fragment without joining across holes.
  cachedHistoryPage(convID: string, limit?: number): Promise<LocalHistoryPage>
  historyPage(
    convID: string,
    before?: string,
    limit?: number,
    window?: SequenceRange,
  ): Promise<LocalHistoryPage>
  // Re-read every position in a retained window, independent of its old item count.
  historyWindow(convID: string, window: SequenceRange): Promise<LocalHistoryPage>
  reset(convID: string, forbidden?: boolean): Promise<void>
  apply(
    convID: string,
    expectedGeneration: number,
    position: pb_history.ReadPosition,
    items: pb_history.MessageState[],
    options?: MessageApplyOptions,
  ): Promise<void>
  reconcileBatch(convID: string, limit?: number): Promise<string[]>
  finishReconcile(convID: string, generation: number): Promise<void>
  saveOutgoing(command: OutgoingCommand, convType: number): Promise<void>
  findOutgoing(id: string): Promise<OutgoingCommand | undefined>
  outgoing(): Promise<OutgoingCommand[]>
  updateOutgoing(command: OutgoingCommand): Promise<void>
  removeFailedOutgoing(ids: string[]): Promise<string[]>
}
