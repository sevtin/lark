import { reactive } from 'vue'
import { api, sameSession } from '../api/client'

type RequestKind = 'friend' | 'group'
const notificationProbeLimit = 1

// Owns pending-request badges and refresh generations; lists use the ordinary page API.
export class NotificationStore {
  friendPending = false
  groupPending = false
  friendRevision = 0
  groupRevision = 0
  private errors: Record<RequestKind, string> = { friend: '', group: '' }
  get error() {
    return [this.errors.friend, this.errors.group].filter(Boolean).join('；')
  }
  private generation = 0
  private tasks = new Map<RequestKind, Promise<void>>()
  private dirty = new Set<RequestKind>()

  reset() {
    ++this.generation
    this.tasks.clear()
    this.dirty.clear()
    this.friendPending = this.groupPending = false
    this.friendRevision = this.groupRevision = 0
    this.errors = { friend: '', group: '' }
  }
  refreshAll() {
    return Promise.all([this.refresh('friend'), this.refresh('group')])
  }
  refresh(kind: RequestKind): Promise<void> {
    this.dirty.add(kind)
    const current = this.tasks.get(kind)
    if (current) return current
    const generation = this.generation
    const session = api.sessions.read()
    if (!session) {
      this.dirty.delete(kind)
      return Promise.resolve()
    }
    const task = (async () => {
      while (this.dirty.delete(kind)) {
        try {
          const data =
            kind === 'friend'
              ? await api.call('api/friend/request_list', {
                  sent: false,
                  pending: true,
                  limit: notificationProbeLimit,
                })
              : await api.call('api/group/request_list', {
                  conv_id: '0',
                  sent: false,
                  pending: true,
                  limit: notificationProbeLimit,
                })
          if (generation !== this.generation || !sameSession(session, api.sessions.read())) return
          if (this.dirty.has(kind)) continue
          if (kind === 'friend') {
            this.friendPending = !!data.items?.length
            this.friendRevision++
          } else {
            this.groupPending = !!data.items?.length
            this.groupRevision++
          }
          this.errors[kind] = ''
        } catch (error) {
          if (generation === this.generation && sameSession(session, api.sessions.read()))
            this.errors[kind] = (error as Error).message
          return
        }
      }
    })().finally(() => {
      if (this.tasks.get(kind) === task) this.tasks.delete(kind)
    })
    this.tasks.set(kind, task)
    return task
  }
  changed(kind: RequestKind) {
    if (kind === 'friend') this.friendPending = true
    else this.groupPending = true
    return this.refresh(kind)
  }
}
export const notifications = reactive(new NotificationStore())
