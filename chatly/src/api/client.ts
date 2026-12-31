import { parse, stringify, LosslessNumber } from 'lossless-json'
import { methods, pb_msg, type Endpoints, type pb_user } from './contracts'

export class ApiError extends Error {
  constructor(
    public code: number,
    message: string,
  ) {
    super(message)
  }
}
export type Session = pb_user.TokenData
const sessionKey = 'chatly.session.v1'

export function sameSession(first: Session | null, second: Session | null): boolean {
  return !!first && !!second && first.uid === second.uid && first.session_id === second.session_id
}

/** Tokens are scoped to this browser tab; refresh is serialized within the tab. */
export class SessionStorage {
  read(): Session | null {
    try {
      return JSON.parse(sessionStorage.getItem(sessionKey) || 'null')
    } catch {
      this.clear()
      return null
    }
  }
  write(session: Session) {
    sessionStorage.setItem(sessionKey, JSON.stringify(session))
  }
  clear() {
    try {
      sessionStorage.removeItem(sessionKey)
    } catch {
      /* Storage can be blocked by browser policy. */
    }
  }
}
export function decode(text: string): unknown {
  return parse(
    text,
    (_key, value) => {
      if (
        typeof value === 'object' &&
        value !== null &&
        'conv_id' in value &&
        'msg_type' in value &&
        'body' in value &&
        (typeof value.body === 'string' || value.body === null)
      ) {
        const bytes = Uint8Array.from(atob(value.body || ''), (char) => char.charCodeAt(0))
        let body = new TextDecoder('utf-8', { fatal: true }).decode(bytes)
        if (
          (value.msg_type === pb_msg.MsgType.MSG_TYPE_OPERATION_TIP ||
            value.msg_type === pb_msg.MsgType.MSG_TYPE_MERGE_FORWARD) &&
          body
        ) {
          // 操作结果与合并转发均可包含普通Message，统一递归解码bytes正文。
          try {
            body = JSON.stringify(decode(body))
          } catch {
            // Body validation belongs to the message service.
          }
        }
        value.body = body
      }
      return value
    },
    (value) => {
      const n = Number(value)
      return Number.isSafeInteger(n) || !/^-?\d+$/.test(value) ? n : value
    },
  )
}
/** The Go protocol expects numeric UID arrays, with string-encoded scalar IDs. */
export function encode(value: unknown): string {
  return (
    stringify(value, (key, item) => {
      if (
        ['member_uids', 'receiver_uids', 'visible_uids', 'conv_ids', 'seqs'].includes(key) &&
        Array.isArray(item)
      ) {
        return item.map((id) => {
          if (!/^[1-9]\d*$/.test(String(id)) || BigInt(id) > 18446744073709551615n)
            throw new Error('无效的用户 ID')
          return new LosslessNumber(String(id))
        })
      }
      return item
    }) || '{}'
  )
}

interface ResponseEnvelope {
  code: number
  msg: string
  data?: unknown
}

async function readEnvelope(response: Response): Promise<ResponseEnvelope | null> {
  try {
    const value = decode(await response.text())
    if (typeof value !== 'object' || value === null || Array.isArray(value)) return null
    if (!('code' in value) || typeof value.code !== 'number' || !Number.isSafeInteger(value.code))
      return null
    if (!('msg' in value) || typeof value.msg !== 'string') return null
    return { code: value.code, msg: value.msg, data: 'data' in value ? value.data : undefined }
  } catch {
    return null
  }
}

export class ApiClient {
  private refreshing: { route: AbortSignal; token: string; promise: Promise<Session> } | null = null
  readonly sessions = new SessionStorage()
  onExpired = () => {}
  private address: string
  private route = new AbortController()
  private pendingConfig?: Promise<void>

  get base() {
    return this.address
  }
  set base(value: string) {
    if (value === this.address) return
    this.address = value
    const previous = this.route
    this.route = new AbortController()
    previous.abort()
  }

  // 缓存可直接使用。后台刷新失败时保留当前地址。
  trackConfigRefresh(task: Promise<void>) {
    const pending = task
      .catch(() => {})
      .finally(() => {
        if (this.pendingConfig === pending) this.pendingConfig = undefined
      })
    this.pendingConfig = pending
  }

  constructor(readonly bootstrap = (import.meta.env.VITE_API_BASE_URL || '').replace(/\/+$/, '')) {
    this.address = bootstrap
  }
  async call<K extends keyof Endpoints>(
    endpoint: K,
    request: Endpoints[K]['req'] = {} as Endpoints[K]['req'],
    retry = true,
  ): Promise<Endpoints[K]['resp']['data']> {
    const privateRequest = endpoint.startsWith('api/')
    let session = this.sessions.read()
    if (privateRequest && !session) throw new ApiError(401, '请先登录')
    if (privateRequest && session && Number(session.access_expires_ts) <= Date.now() + 15000) {
      const original = session
      session = await this.refresh()
      // Refresh yields control; a login change must stop the old command before sending it.
      if (!sameSession(this.sessions.read(), original)) throw new ApiError(401, '会话已变更')
    }
    const configRequest = endpoint === 'open/user/app_config'
    const method = methods[endpoint]
    const canRestart =
      !configRequest &&
      (method === 'GET' ||
        endpoint === 'api/conversation/list' ||
        endpoint === 'api/conversation/details' ||
        endpoint === 'api/user/issue_ws_token')
    const route = this.route.signal
    const url = new URL(
      `${configRequest ? this.bootstrap : this.base}/${endpoint}`,
      location.origin,
    )
    const multipart = request instanceof FormData
    if (method === 'GET')
      Object.entries(request).forEach(([key, value]) => {
        if (value !== undefined && value !== null) url.searchParams.set(key, String(value))
      })
    const timeout = AbortSignal.timeout(configRequest ? 5000 : 20000)
    const options: RequestInit = {
      method,
      headers: {
        ...(privateRequest && session ? { Authorization: `Bearer ${session.access_token}` } : {}),
        ...(!multipart && method === 'POST' ? { 'Content-Type': 'application/json' } : {}),
      },
      body: method === 'GET' ? undefined : multipart ? request : encode(request),
      cache: configRequest ? 'no-store' : 'default',
      signal: canRestart ? AbortSignal.any([route, timeout]) : timeout,
    }
    let response: Response
    let result: ResponseEnvelope | null
    try {
      response = await fetch(url, options)
      result = await readEnvelope(response)
      if (!configRequest && (!response.ok || result?.code !== 0) && this.pendingConfig)
        await this.pendingConfig
    } catch (error) {
      if (canRestart && this.pendingConfig) await this.pendingConfig
      if (!canRestart || !route.aborted) throw error
      return this.restartRead(endpoint, request, session, retry)
    }
    if (!configRequest && route.aborted) {
      if (canRestart) return this.restartRead(endpoint, request, session, retry)
      // 已提交的写操作不能在新地址重放，也不能用旧地址的 401 触发退出。
      throw new ApiError(0, '服务地址已变更，请确认操作结果')
    }
    const current = this.sessions.read()
    if (privateRequest && !sameSession(current, session)) throw new ApiError(401, '会话已变更')
    if (privateRequest && (response.status === 401 || result?.code === 401)) {
      if (retry) {
        // Another request may already have rotated the rejected access token.
        if (current?.access_token === session?.access_token) await this.refresh()
        // Refresh yields control; a new login may complete before this request resumes.
        const renewed = this.sessions.read()
        if (!sameSession(renewed, session)) throw new ApiError(401, '会话已变更')
        return this.call(endpoint, request, false)
      }
      if (current?.access_token === session?.access_token) this.expire()
    }
    if (!result) throw new ApiError(response.status, '服务响应无效，请检查网关连接')
    if (!response.ok || result.code !== 0)
      throw new ApiError(result.code || response.status, result.msg || '请求失败，请稍后重试')
    return result.data as Endpoints[K]['resp']['data']
  }
  private restartRead<K extends keyof Endpoints>(
    endpoint: K,
    request: Endpoints[K]['req'],
    session: Session | null,
    retry: boolean,
  ) {
    if (endpoint.startsWith('api/') && !sameSession(this.sessions.read(), session))
      throw new ApiError(401, '会话已变更')
    return this.call(endpoint, request, retry)
  }

  async refresh(): Promise<Session> {
    let old = this.sessions.read()
    // 刷新令牌只能使用一次，启动期间先确定地址再发起轮换。
    if (this.pendingConfig) {
      await this.pendingConfig
      const current = this.sessions.read()
      if (!sameSession(old, current)) throw new ApiError(401, '会话已变更')
      old = current
    }
    const route = this.route.signal
    if (old && this.refreshing?.route === route && this.refreshing.token === old.refresh_token)
      return this.refreshing.promise
    const refreshExpires = Number(old?.refresh_expires_ts)
    if (
      !old ||
      !old.refresh_token ||
      !Number.isFinite(refreshExpires) ||
      refreshExpires <= Date.now()
    ) {
      this.expire()
      throw new ApiError(401, '登录已失效，请重新登录')
    }
    const promise = this.call('open/user/refresh_token', { refresh_token: old.refresh_token })
      .then((session) => {
        // Logout during an in-flight refresh must not resurrect a session.
        if (route.aborted || this.sessions.read()?.refresh_token !== old.refresh_token)
          throw new ApiError(401, '会话已变更')
        this.sessions.write(session)
        return session
      })
      .catch((error) => {
        // Network failures may be retried; only an explicit credential rejection logs out.
        if (
          !route.aborted &&
          this.sessions.read()?.refresh_token === old.refresh_token &&
          error instanceof ApiError &&
          [401, 1404, 1702].includes(error.code)
        )
          this.expire()
        throw error
      })
      .finally(() => {
        if (this.refreshing?.promise === promise) this.refreshing = null
      })
    this.refreshing = { route, token: old.refresh_token, promise }
    return promise
  }
  expire() {
    this.sessions.clear()
    this.onExpired()
  }
}
export const api = new ApiClient()
