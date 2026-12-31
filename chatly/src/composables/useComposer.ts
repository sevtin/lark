import { computed, nextTick, ref, watch, type Ref } from 'vue'
import { useMessage, type InputInst } from 'naive-ui'
import { api } from '../api/client'
import { chat } from '../stores/chat'
import { field } from './actions'
import { useActionScope } from './useActionScope'
import type { GroupMemberSelection } from '../models/group-members'
import type { Message } from '../models/chat'
import { pb_msg } from '../api/contracts'
import {
  composeMentionMessage,
  mentionQuery,
  selectDraftMention,
  type DraftMention,
  type MentionQuery,
} from '../models/mentions'

const maxMentionCount = 500

/** Drafts, uploads and rich-message composition. */
export function useComposer(reply: Ref<Message | null>) {
  const { openAction, captureScope } = useActionScope(
    () => `${chat.profile?.uid}:${chat.selected?.conversation.conv_id}:${chat.canWrite()}`,
  )
  const toast = useMessage(),
    uploading = ref(false)
  const editor = ref<InputInst | null>(null)
  const mentionPicker = ref<{ move: (direction: number) => void; choose: () => boolean } | null>(null)
  const mentionTrigger = ref<MentionQuery | null>(null)
  let dismissedTrigger: { text: string; caret: number } | null = null
  watch(
    () => chat.selected?.conversation.conv_id,
    () => {
      mentionTrigger.value = null
      dismissedTrigger = null
    },
  )
  watch(
    () => chat.canWrite(),
    (allowed) => {
      if (!allowed) mentionTrigger.value = null
    },
  )
  const draft = computed({
    get: () => chat.drafts[chat.selected?.conversation.conv_id || ''] || '',
    set: (value) => {
      const id = chat.selected?.conversation.conv_id
      if (!id || !chat.canWrite()) return
      dismissedTrigger = null
      void chat.setDraft(value, chat.draftMentions[id] || [])
      void nextTick(updateMentionQuery)
    },
  })
  const activeDraftMentions = computed(
    () => chat.draftMentions[chat.selected?.conversation.conv_id || ''] || [],
  )
  const canSendDraft = computed(
    () => chat.canWrite() && (!!draft.value.trim() || activeDraftMentions.value.length > 0),
  )
  function removeMention(mention: DraftMention) {
    const id = chat.selected?.conversation.conv_id
    if (!id || !chat.canWrite()) return
    const remaining = (chat.draftMentions[id] || []).filter((selected) => selected.uid !== mention.uid)
    void chat.setDraft(draft.value, remaining)
  }
  function updateMentionQuery() {
    const textarea = editor.value?.textareaElRef
    if (!textarea || !chat.selected || !chat.canWrite() || chat.selected.conversation.conv_type !== 2) {
      mentionTrigger.value = null
      return
    }
    if (textarea.selectionStart !== textarea.selectionEnd) {
      mentionTrigger.value = null
      return
    }
    const range = mentionQuery(draft.value, textarea.selectionStart)
    mentionTrigger.value =
      range &&
      !(dismissedTrigger?.text === draft.value && dismissedTrigger.caret === textarea.selectionStart)
        ? range
        : null
  }
  async function beginMention() {
    const textarea = editor.value?.textareaElRef
    if (!textarea || !chat.selected || !chat.canWrite() || chat.selected.conversation.conv_type !== 2) return
    const isCurrent = captureScope()
    const start = textarea.selectionStart
    const end = textarea.selectionEnd
    const prefix = start > 0 && !/\s/u.test(draft.value[start - 1]!) ? ' @' : '@'
    const updated = draft.value.slice(0, start) + prefix + draft.value.slice(end)
    dismissedTrigger = null
    draft.value = updated
    await nextTick()
    if (!isCurrent()) return
    editor.value?.focus()
    editor.value?.textareaElRef?.setSelectionRange(start + prefix.length, start + prefix.length)
    updateMentionQuery()
  }
  async function selectMention(member: GroupMemberSelection) {
    const id = chat.selected?.conversation.conv_id
    const range = mentionTrigger.value
    if (!id || !range || !chat.canWrite()) return
    const current = chat.draftMentions[id] || []
    if (member.uid !== '0' && !current.some((selected) => selected.uid === member.uid) &&
      current.length >= maxMentionCount) {
      toast.warning(`最多提醒 ${maxMentionCount} 位成员`)
      return
    }
    const isCurrent = captureScope()
    const name = member.uid === '0' ? '所有人' : member.name
    const selected = selectDraftMention(current, { uid: member.uid, display_name: name })
    void chat.setDraft(draft.value.slice(0, range.start) + draft.value.slice(range.end), selected)
    mentionTrigger.value = null
    await nextTick()
    if (!isCurrent()) return
    editor.value?.focus()
    editor.value?.textareaElRef?.setSelectionRange(range.start, range.start)
  }
  async function send() {
    const original = draft.value
    const content = original.trim()
    const selected = [...activeDraftMentions.value]
    if ((!content && !selected.length) || !chat.selected || !chat.canWrite()) return
    const conversationID = chat.selected.conversation.conv_id
    const isCurrent = captureScope()
    const seq = reply.value?.msg_seq
    const { text, mentions } = composeMentionMessage(content, selected)
    reply.value = null
    const saved = await chat.send(
      text,
      mentions.length ? 6 : 1,
      JSON.stringify(mentions.length ? { content: text, mentions } : { content: text }),
      seq,
    )
    const currentMentions = chat.draftMentions[conversationID] || []
    if (saved && isCurrent() && draft.value === original &&
      currentMentions.length === selected.length &&
      selected.every((mention, index) =>
        currentMentions[index]?.uid === mention.uid &&
        currentMentions[index]?.display_name === mention.display_name)
    ) void chat.setDraft('', [])
  }
  function enter(event: KeyboardEvent) {
    if (mentionTrigger.value && !event.isComposing) {
      if (event.key === 'Escape') {
        event.preventDefault()
        dismissedTrigger = {
          text: draft.value,
          caret: editor.value?.textareaElRef?.selectionStart || 0,
        }
        mentionTrigger.value = null
        return
      }
      if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
        event.preventDefault()
        mentionPicker.value?.move(event.key === 'ArrowDown' ? 1 : -1)
        return
      }
      if (event.key === 'Enter') {
        event.preventDefault()
        mentionPicker.value?.choose()
        return
      }
    }
    if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) {
      event.preventDefault()
      void send()
    }
  }
  async function attachment(event: Event) {
    const input = event.target as HTMLInputElement,
      file = input.files?.[0]
    input.value = ''
    if (file) await sendAttachment(file)
  }
  async function mediaMetadata(
    file: File,
  ): Promise<{ duration_ms: number; width: number; height: number }> {
    const url = URL.createObjectURL(file),
      element = document.createElement(file.type.startsWith('video/') ? 'video' : 'audio')
    try {
      return await new Promise((resolve, reject) => {
        const timer = setTimeout(
          () => reject(new Error('无法读取媒体信息，请选择有效的音视频文件')),
          10000,
        )
        element.onloadedmetadata = () => {
          clearTimeout(timer)
          if (!Number.isFinite(element.duration) || element.duration <= 0) {
            reject(new Error('音视频时长无效'))
            return
          }
          resolve({
            duration_ms: Math.round(element.duration * 1000),
            width: element instanceof HTMLVideoElement ? element.videoWidth : 0,
            height: element instanceof HTMLVideoElement ? element.videoHeight : 0,
          })
        }
        element.onerror = () => {
          clearTimeout(timer)
          reject(new Error('浏览器不支持此音视频格式'))
        }
        element.src = url
      })
    } finally {
      URL.revokeObjectURL(url)
      element.removeAttribute('src')
      element.load()
    }
  }
  async function sendAttachment(file: File, knownDuration?: number) {
    if (!chat.selected || !chat.canWrite() || uploading.value) return
    const isCurrent = captureScope()
    const isImage = file.type.startsWith('image/'),
      isVideo = file.type.startsWith('video/'),
      isAudio = file.type.startsWith('audio/')
    uploading.value = true
    try {
      if (file.size > (isImage ? 10 : 20) * 1024 * 1024)
        throw new Error(isImage ? '图片不能超过 10 MiB' : '文件不能超过 20 MiB')
      const media = knownDuration
        ? { duration_ms: knownDuration, width: 0, height: 0 }
        : isVideo || isAudio
          ? await mediaMetadata(file)
          : null
      if (!isCurrent()) return
      const form = new FormData()
      form.append('file', file)
      const data = await api.call(isImage ? 'api/oss/upload_image' : 'api/oss/upload_file', form)
      if (!isCurrent()) return
      const object = {
        resource_id: data.resource_id,
        size_bytes: data.size_bytes,
        mime_type: data.mime_type,
        expires_ts: 0,
      }
      const body = isImage
        ? { source: { object, width: data.width, height: data.height }, caption: file.name }
        : media
          ? { source: object, ...media, caption: file.name }
          : { source: object, file_name: file.name }
      await chat.send(
        isImage ? '[图片]' : isVideo ? '[视频]' : isAudio ? '[语音]' : `[文件] ${file.name}`,
        isImage ? 2 : isVideo ? 4 : isAudio ? 3 : 5,
        JSON.stringify(body),
      )
    } catch (e) {
      if (isCurrent()) toast.error((e as Error).message)
    } finally {
      uploading.value = false
    }
  }
  function paste(event: ClipboardEvent) {
    const file = [...(event.clipboardData?.files || [])][0]
    if (file) {
      event.preventDefault()
      void sendAttachment(file)
    }
  }
  function drop(event: DragEvent) {
    const file = event.dataTransfer?.files[0]
    if (file) void sendAttachment(file)
  }
  function share(action: string) {
    if (!chat.selected || !chat.canWrite()) return
    if (action === 'link')
      openAction({
        title: '分享链接',
        fields: [
          field('url', '网页地址', 'text', true),
          field('title', '标题'),
          field('description', '说明', 'textarea'),
        ],
        submit: async (v) => {
          const url = new URL(v.url)
          if (!['http:', 'https:'].includes(url.protocol))
            throw new Error('请输入 HTTP 或 HTTPS 地址')
          await chat.send('[链接]', 10, JSON.stringify(v))
        },
      })
    if (action === 'card')
      openAction({
        title: '分享名片',
        fields: [field('target', '好友或群聊', 'contact_card', true)],
        submitLabel: '发送',
        submit: async (v) => {
          const target = String(v.target)
          const friend = chat.friends.find((item) => `friend:${item.friend_uid}` === target)
          const group = chat.groups.find(
            (item) => item.conv_type === 2 && `group:${item.conv_id}` === target,
          )
          const profile = friend && chat.profiles[friend.friend_uid]
          const card = friend
            ? {
                card_type: pb_msg.CardType.CARD_TYPE_USER,
                target_id: friend.friend_uid,
                display_name: profile?.nickname || friend.nickname || friend.friend_uid,
                description: profile?.bio || '',
              }
            : group
              ? {
                  card_type: pb_msg.CardType.CARD_TYPE_GROUP,
                  target_id: group.conv_id,
                  display_name: group.conv_name,
                  description: group.about || '',
                }
              : null
          if (!card) throw new Error('请选择通讯录中的好友或群聊')
          await chat.send('[名片]', 8, JSON.stringify(card))
        },
      })
    if (action === 'location')
      openAction({
        title: '分享位置',
        fields: [
          field('title', '地点名称', 'text', true),
          field('address', '详细地址'),
          field('longitude', '经度', 'text', true),
          field('latitude', '纬度', 'text', true),
        ],
        submit: async (v) => {
          const longitude = Number(v.longitude),
            latitude = Number(v.latitude)
          if (
            !Number.isFinite(longitude) ||
            !Number.isFinite(latitude) ||
            Math.abs(longitude) > 180 ||
            Math.abs(latitude) > 90
          )
            throw new Error('请输入有效的经纬度')
          await chat.send('[位置]', 9, JSON.stringify({ ...v, longitude, latitude }))
        },
      })
    if (action === 'private_message' && chat.selected.conversation.conv_type === 2) {
      openAction({
        title: '仅向指定成员发送',
        description: '此条消息仅对你与所选成员可见。',
        fields: [
          {
            ...field('recipients', '接收成员', 'group_members', true),
            convId: chat.selected.conversation.conv_id,
            max: 500,
          },
          field('content', '消息内容', 'textarea', true),
        ],
        initial: { recipients: [] },
        submit: async (v) => {
          const members = v.recipients as GroupMemberSelection[]
          if (
            !Array.isArray(members) ||
            !members.length ||
            members.length > 500 ||
            members.some((member) => !/^[1-9]\d*$/.test(member.uid))
          )
            throw new Error('请选择有效的群成员，最多 500 人')
          await chat.send(
            v.content,
            1,
            JSON.stringify({ content: v.content }),
            undefined,
            members.map((member) => member.uid),
          )
        },
      })
    }
  }

  return {
    draft,
    editor,
    mentionPicker,
    mentionTrigger,
    activeDraftMentions,
    canSendDraft,
    removeMention,
    updateMentionQuery,
    selectMention,
    beginMention,
    uploading,
    send,
    enter,
    attachment,
    sendAttachment,
    paste,
    drop,
    share,
  }
}
