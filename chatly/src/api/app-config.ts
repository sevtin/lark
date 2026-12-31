import { shallowRef } from 'vue'
import { api, type ApiClient } from './client'
import type { pb_user } from './contracts'

const current = shallowRef<pb_user.AppConfigData>()

function address(value: unknown) {
  if (typeof value !== 'string') throw new Error('缺少服务地址')
  const url = new URL(value)
  if (
    !['https:', 'http:'].includes(url.protocol) ||
    (location.protocol === 'https:' && url.protocol !== 'https:') ||
    url.username ||
    url.password ||
    url.search ||
    url.hash
  )
    throw new Error('服务地址无效')
  return url.href.replace(/\/+$/, '')
}

function apply(client: ApiClient, data: pb_user.AppConfigData) {
  const config = {
    ...data,
    api_url: address(data.api_url),
    resource_url: address(data.resource_url),
  }
  client.base = config.api_url
  current.value = config
  return config
}

// 每次启动从固定入口刷新；已有配置时不等待网络。
export async function loadAppConfig(client = api) {
  const key = 'chatly.app_config:' + new URL(client.bootstrap + '/', location.origin).href
  let cached = false
  try {
    const raw = localStorage.getItem(key)
    if (raw) {
      apply(client, JSON.parse(raw))
      cached = true
    }
  } catch {
    // 存储被禁用或缓存损坏时使用本次请求。
  }
  const refresh = client.call('open/user/app_config').then((data) => {
    const config = apply(client, data)
    try {
      localStorage.setItem(key, JSON.stringify(config))
    } catch {
      // 存储空间不足不影响本次启动。
    }
  })
  if (!cached) return refresh
  client.trackConfigRefresh(refresh)
}

export function resourceUrl(id?: string) {
  const root = current.value?.resource_url
  if (!root || typeof id !== 'string' || !/^[A-Za-z0-9_-]+(?:\.[A-Za-z0-9]+)?$/.test(id))
    return undefined
  return root + '/' + id
}
