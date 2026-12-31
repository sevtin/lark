import { chat } from '../stores/chat'
import { api, sameSession } from './client'
import { pb_msg } from './contracts'
import type { Message } from '../models/chat'

export const maxForwardTargets = 100000
export const maxForwardMessages = 100
const base64ChunkBytes = 32768
export interface ForwardTarget {
  conv_id: string
  conv_type: number
  label: string
}

export async function encodeForwardTargets(targets: ForwardTarget[]): Promise<string> {
  const groups = new Map<number, string[]>()
  for (const target of targets) {
    if (!groups.has(target.conv_type)) groups.set(target.conv_type, [])
    groups.get(target.conv_type)!.push(target.conv_id)
  }
  const data = JSON.stringify([...groups].map(([conv_type, conv_ids]) => ({ conv_type, conv_ids })))
  const stream = new Blob([data]).stream().pipeThrough(new CompressionStream('gzip'))
  const bytes = new Uint8Array(await new Response(stream).arrayBuffer())
  let binary = ''
  for (let offset = 0; offset < bytes.length; offset += base64ChunkBytes)
    binary += String.fromCharCode(...bytes.subarray(offset, offset + base64ChunkBytes))
  return btoa(binary)
}

// One server task owns all targets; acceptance is not a per-target success result.
export async function forwardBatch(
  targets: ForwardTarget[],
  requestID: string,
  sources: Message[],
  title: string,
  mode: pb_msg.ForwardMode,
  canContinue: () => boolean,
): Promise<boolean> {
  const owner = api.sessions.read()
  if (!owner) throw new Error('请先登录')
  if (!sources.length || sources.length > maxForwardMessages)
    throw new Error(`每次选择1至${maxForwardMessages}条消息`)
  if (targets.length > maxForwardTargets)
    throw new Error(`每次最多转发到 ${maxForwardTargets} 个会话`)
  if (!targets.length || !canContinue()) return false
  const targets_gzip = await encodeForwardTargets(targets)
  if (!canContinue() || !sameSession(api.sessions.read(), owner)) return false
  const result = await chat.batchForward({
    request_uuid: requestID,
    targets_gzip,
    title,
    mode,
    items: sources.map((source) => ({
      conv_id: source.conv_id,
      srv_msg_id: source.srv_msg_id,
    })),
  })
  if (!sameSession(api.sessions.read(), owner)) return false
  if (!result.accepted) throw new Error('服务未接收转发任务')
  return true
}
