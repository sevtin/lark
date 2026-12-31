import {
  MessageSyncStatus,
  OutgoingState,
  MessageSyncResultCode,
  messageLimits,
} from './message-policy'
import type { MessageRemote } from './message-remote'
import { pb_history } from '../api/contracts'
import { ApiError } from '../api/client'
import type { Endpoints, pb_msg } from '../api/contracts'
import type { PendingMessage } from './chat'
import type { MessageStore, OutgoingCommand } from './message-store'
import type { MessageSyncService } from './message-sync'

const businessRejectionCodeMin = 2000
const businessRejectionCodeMaxExclusive = 5000

export type MessageEndpoint = Exclude<
  Extract<keyof Endpoints, `api/msg/${string}`>,
  'api/msg/batch_forward'
>
export class OutgoingCommandService {
  private stopped = false
  private running = new Map<string, Promise<pb_msg.AcceptedData>>()
  constructor(
    readonly api: MessageRemote,
    readonly repository: MessageStore,
    readonly sync: Pick<MessageSyncService, 'history' | 'request'>,
    readonly epoch: string,
    readonly changed: () => void,
    readonly now: () => number = Date.now,
    readonly epochChanged: () => void = () => {},
    readonly committed: (command: OutgoingCommand) => void = () => {},
  ) {}
  stop() {
    this.stopped = true
  }
  async submit<K extends MessageEndpoint>(
    endpoint: K,
    request: Endpoints[K]['req'],
    pending?: PendingMessage,
  ): Promise<pb_msg.AcceptedData> {
    if (this.stopped) throw new Error('消息发送任务已停止')
    const body = request as Record<string, unknown>
    const id = String(body.cli_msg_id || body.request_uuid || '')
    if (!id || !request.conv_id || !request.conv_type) throw new Error('消息命令缺少请求标识或会话')
    const command: OutgoingCommand = {
      key: [this.repository.uid, id],
      uid: this.repository.uid,
      convID: request.conv_id,
      pending,
      operation: endpoint.slice('api/msg/'.length),
      request: { ...request, expected_server_epoch: this.epoch },
      epoch: this.epoch,
      nextRetry: 0,
      attempts: 0,
      state: OutgoingState.Queued,
    }
    await this.repository.saveOutgoing(command, request.conv_type)
    this.changed()
    return this.execute(id)
  }
  async retry(id: string) {
    return this.execute(id)
  }
  private execute(id: string): Promise<pb_msg.AcceptedData> {
    const previous = this.running.get(id)
    if (previous) return previous
    const task = this.run(id)
      .catch((error) => {
        if (
          error instanceof ApiError &&
          error.code === MessageSyncResultCode.EpochChanged &&
          !this.stopped
        ) {
          this.stopped = true
          this.epochChanged()
        }
        throw error
      })
      .finally(() => {
        if (this.running.get(id) === task) this.running.delete(id)
      })
    this.running.set(id, task)
    return task
  }
  private async run(id: string): Promise<pb_msg.AcceptedData> {
    const command = await this.repository.findOutgoing(id)
    if (!command || this.stopped) throw new Error('发送命令已失效')
    if (command.epoch !== this.epoch) throw new Error('待发送命令属于旧服务端代次，请手动处理')
    if (command.state === OutgoingState.Committed) {
      this.committed(command)
      return { request_uuid: id, accepted: true }
    }
    if (command.state === OutgoingState.Failed)
      throw new Error(command.pending?.error || '命令已被服务端拒绝')
    if (command.attempts && (await this.recoverResult(command)))
      return { request_uuid: id, accepted: true }
    if (await this.pauseIfRetryUnsafe(command)) return { request_uuid: id, accepted: false }
    if (command.nextRetry > this.now())
      return { request_uuid: id, accepted: command.state === OutgoingState.Accepted }
    if (!(await this.prepareSubmission(command))) return { request_uuid: id, accepted: false }
    return this.send(command)
  }
  private async recoverResult(command: OutgoingCommand): Promise<boolean> {
    const result = await this.api.call('api/history/result', {
      conv_id: command.convID,
      operation: command.operation,
      request_uuid: command.key[1]!,
      expected_server_epoch: this.epoch,
    })
    if (this.stopped) throw new Error('发送任务已停止')
    if (result.server_epoch !== this.epoch) {
      this.stopped = true
      this.epochChanged()
      throw new ApiError(MessageSyncResultCode.EpochChanged, '服务端数据代次已变化')
    }
    if (result.state === pb_history.CommandResultState.COMMAND_RESULT_UNKNOWN) return false
    command.state =
      result.state === pb_history.CommandResultState.COMMAND_RESULT_COMMITTED
        ? OutgoingState.Committed
        : OutgoingState.Failed
    command.resultSeq = result.msg_seq
    if (command.pending) {
      command.pending.state = OutgoingState.Failed
      command.pending.error = result.result_msg
    }
    await this.repository.updateOutgoing(command)
    this.changed()
    if (command.state === OutgoingState.Failed)
      throw new ApiError(result.result_code, result.result_msg)
    this.committed(command)
    await this.sync.request(command.convID, Number(command.request.conv_type))
    return true
  }
  private async prepareSubmission(command: OutgoingCommand): Promise<boolean> {
    // A live, authorized snapshot precedes every actual network submission.
    const state = await this.repository.state(command.convID)
    if (state?.status === MessageSyncStatus.Forbidden || state?.needsAccessCheck) return false
    await this.sync.history(command.convID, Number(command.request.conv_type), { limit: 1 })
    if (this.stopped) throw new Error('发送任务已停止')
    if (await this.pauseIfRetryUnsafe(command)) return false
    const now = this.now()
    command.deadline ??= now + messageLimits.commandRetryWindowMs
    command.lastAttempt = now
    command.attempts++
    command.state = OutgoingState.Sending
    command.nextRetry = now + messageLimits.commandRetryDelayMs
    if (command.pending) command.pending.state = OutgoingState.Sending
    await this.repository.updateOutgoing(command)
    this.changed()
    if (this.stopped) throw new Error('发送任务已停止')
    if (await this.pauseIfRetryUnsafe(command)) return false
    return true
  }
  private async send(command: OutgoingCommand): Promise<pb_msg.AcceptedData> {
    // Preparation yields; the owner may have stopped before this dispatch.
    if (this.stopped) throw new Error('发送任务已停止')
    try {
      const result = await this.api.call(
        `api/msg/${command.operation}` as MessageEndpoint,
        command.request as Endpoints[MessageEndpoint]['req'],
      )
      if (this.stopped) return result
      command.state = result.accepted ? OutgoingState.Accepted : OutgoingState.NeedsConfirmation
      if (command.pending) command.pending.state = command.state
      await this.repository.updateOutgoing(command)
      this.changed()
      return result
    } catch (error) {
      if (this.stopped) throw error
      const rejected =
        error instanceof ApiError &&
        error.code >= businessRejectionCodeMin &&
        error.code < businessRejectionCodeMaxExclusive
      command.state = rejected ? OutgoingState.Failed : OutgoingState.Sending
      if (command.pending) {
        command.pending.state = command.state
        command.pending.error = (error as Error).message
      }
      await this.repository.updateOutgoing(command)
      this.changed()
      throw error
    }
  }
  private async pauseIfRetryUnsafe(command: OutgoingCommand): Promise<boolean> {
    const now = this.now()
    if (
      command.state !== OutgoingState.NeedsConfirmation &&
      (command.deadline === undefined || now < command.deadline) &&
      (command.lastAttempt === undefined || now >= command.lastAttempt)
    )
      return false
    command.state = OutgoingState.NeedsConfirmation
    if (command.pending) command.pending.state = OutgoingState.NeedsConfirmation
    await this.repository.updateOutgoing(command)
    this.changed()
    return true
  }
  async resume() {
    let failure: unknown
    for (const command of await this.repository.outgoing()) {
      if (this.stopped) break
      // Reapply persisted read outcomes after a crash between committing the
      // command and publishing its read watermark. The consumer is idempotent.
      if (command.state === OutgoingState.Committed) this.committed(command)
      if (command.state !== OutgoingState.Committed && command.state !== OutgoingState.Failed) {
        try {
          await this.execute(command.key[1]!)
        } catch (error) {
          failure ??= error
        }
      }
    }
    if (failure) throw failure
  }
}
