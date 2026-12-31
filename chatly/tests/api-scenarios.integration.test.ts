// @vitest-environment happy-dom
// @vitest-environment-options {"url":"http://127.0.0.1:5173"}
import 'fake-indexeddb/auto'
import { fixtureMessageEpoch } from './helpers/integration-message-epoch'
import { expect, it, vi } from 'vitest'
import { createApp, defineComponent, h, nextTick, ref } from 'vue'
import { NMessageProvider } from 'naive-ui'
import { readFile, writeFile, mkdir, readdir } from 'node:fs/promises'
import AuthView from '../src/views/AuthView.vue'
import SettingsPanel from '../src/components/SettingsPanel.vue'
import ContactsPanel from '../src/components/ContactsPanel.vue'
import FriendNotifications from '../src/components/FriendNotifications.vue'
import GroupPanel from '../src/components/GroupPanel.vue'
import ActionDialog from '../src/components/ActionDialog.vue'
import { api, type Session } from '../src/api/client'
import { methods, pb_msg } from '../src/api/contracts'
import { chat } from '../src/stores/chat'
import { actionDialog, closeAction, submitAction } from '../src/composables/actions'
import { useCreateGroup } from '../src/composables/useCreateGroup'
import { useComposer } from '../src/composables/useComposer'
import { useChatActions } from '../src/composables/useChatActions'
import { loadPage } from '../src/api/pages'
import { forwardBatch } from '../src/api/forward'
import type { Message } from '../src/models/chat'
import type { Component } from 'vue'

// happy-dom has no layout engine; deliver the ResizeObserver events a browser emits.
vi.hoisted(() => {
  class LayoutObserver {
    private targets = new Set<Element>()
    constructor(private callback: ResizeObserverCallback) {}
    observe(target: Element) {
      this.targets.add(target)
      queueMicrotask(() => {
        if (!this.targets.has(target)) return
        const height = target.classList.contains('virtual-collection-row') ? 80 : 480
        const size = [{ blockSize: height, inlineSize: 900 }]
        this.callback(
          [
            {
              target,
              contentRect: new DOMRect(0, 0, 900, height),
              borderBoxSize: size,
              contentBoxSize: size,
              devicePixelContentBoxSize: size,
            },
          ],
          this as unknown as ResizeObserver,
        )
      })
    }
    unobserve(target: Element) {
      this.targets.delete(target)
    }
    disconnect() {
      this.targets.clear()
    }
  }
  globalThis.ResizeObserver = LayoutObserver
  window.ResizeObserver = LayoutObserver
})

// Real HTTP and actual component handlers. No mocked API, repository or store.
// All fixtures are newly created users/groups on the loopback development stack.
it.skipIf(process.env.CHATLY_UI_INTEGRATION !== '1')(
  'exercises all registered API workflows with real Chatly components and service roles',
  async () => {
    const code = process.env.CHATLY_TEST_CODE
    const base = new URL(process.env.CHATLY_TEST_BASE || location.origin)
    vi.stubGlobal('location', { origin: base.origin, href: base.href, hostname: base.hostname })
    if (!code || !['127.0.0.1', 'localhost'].includes(location.hostname))
      throw new Error('Only explicitly enabled local development integration is allowed')
    type User = { phone: string; password: string; session: Session; account: string }
    const users: User[] = []
    const groups = new Map<string, User>()
    const calls: { endpoint: string; phase: string; success: boolean; code?: number }[] = []
    const results: { scenario: string; result: string }[] = []
    let phase = 'setup',
      active: User | undefined,
      mounted: (() => void) | undefined
    const originalCall = api.call.bind(api)
    vi.spyOn(api, 'call').mockImplementation(async (endpoint, request, retry) => {
      try {
        if (endpoint.startsWith('api/msg/') && api.sessions.read())
          request = {
            ...request,
            expected_server_epoch: await fixtureMessageEpoch(base.origin, api.sessions.read()!),
          }
        const value = await originalCall(endpoint, request, retry)
        calls.push({ endpoint, phase, success: true })
        return value
      } catch (error) {
        calls.push({ endpoint, phase, success: false, code: (error as { code?: number }).code })
        throw error
      }
    })
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
    vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(480)
    vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(480)
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue(
      new DOMRect(0, 0, 900, 480),
    )
    const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms))
    async function until(check: () => unknown | Promise<unknown>) {
      for (let n = 0; n < 100; n++) {
        if (await check()) return
        await sleep(50)
      }
      throw new Error('Timed out: ' + results.at(-1)?.scenario + ' / ' + chat.error)
    }
    async function scenario(name: string, run: () => Promise<void>) {
      phase = 'component'
      try {
        await run()
        results.push({ scenario: name, result: 'PASS' })
        console.log('PASS', name)
      } catch (error) {
        console.error('FAIL', name, (error as Error).message)
        results.push({ scenario: name, result: 'FAIL: ' + (error as Error).message })
        throw error
      } finally {
        phase = 'setup'
      }
    }
    function unmount() {
      mounted?.()
      mounted = undefined
      closeAction()
    }
    async function mount(view: Component, name: string, props: Record<string, unknown> = {}) {
      unmount()
      const host = document.createElement('div')
      document.body.append(host)
      const app = createApp({
        render: () =>
          h(NMessageProvider, null, { default: () => [h(view, props), h(ActionDialog)] }),
      })
      app.mount(host)
      mounted = () => {
        app.unmount()
        host.remove()
      }
      await nextTick()
      const node = [...host.querySelectorAll('*')]
        .map((el) => (el as any).__vueParentComponent)
        .find((c) => c?.type.__name === name || c?.type.name === name)
      if (!node) throw new Error('Missing mounted component ' + name)
      return node.setupState as any
    }
    async function settings() {
      const vm = await mount(SettingsPanel, 'SettingsPanel')
      await until(() => vm.config || vm.error)
      expect(vm.error).toBe('')
      return vm
    }
    async function contacts() {
      return mount(ContactsPanel, 'ContactsPanel')
    }
    async function group(id: string) {
      const vm = await mount(GroupPanel, 'GroupPanel', { id })
      await until(() => (vm.group && vm.self ? vm.group : null) || vm.error)
      expect(vm.error).toBe('')
      return vm
    }
    async function action(values: Record<string, unknown> = {}, success: boolean | null = true) {
      Object.assign(actionDialog.values, values)
      const result = await submitAction()
      if (success !== null) expect(result, actionDialog.error).toBe(success)
      await nextTick()
    }
    async function activate(user: User) {
      unmount()
      if (active) active.session = api.sessions.read() || active.session
      chat.reset()
      active = user
      api.sessions.write(user.session)
      await chat.start()
      expect(chat.error).toBe('')
    }
    const accountPrefix = 'q' + Date.now().toString(36)
    let main = '',
      privateID = ''
    try {
      await scenario(
        'registration: ten independent accounts through AuthView; validation and automatic bootstrap',
        async () => {
          const config = await api.call('open/user/app_config')
          expect(config.api_url).toMatch(/^https?:\/\//)
          expect(config.resource_url).toMatch(/^https?:\/\//)
          for (let n = 0; n < 10; n++) {
            unmount()
            chat.reset()
            api.sessions.clear()
            const vm = await mount(AuthView, 'AuthView')
            vm.mode = 'sign_up'
            const user: User = {
              phone: '198' + String(Date.now()).slice(-7) + n,
              password: 'QA-local-123456',
              account: accountPrefix + n,
              session: null as never,
            }
            vm.form = {
              account_id: '',
              country_code: '+86',
              phone: user.phone,
              nickname: 'Scenario QA ' + n,
              password: user.password,
              code,
            }
            await vm.sendCode()
            expect(vm.error).toBe('')
            await vm.submit()
            expect(vm.error).toBe('')
            user.session = api.sessions.read()!
            expect(user.session.uid).toMatch(/^\d+$/)
            users.push(user)
            active = user
            const vmSettings = await settings()
            vmSettings.editProfile()
            await action({ account_id: user.account, bio: 'scenario fixture' })
            expect(chat.profile?.account_id).toBe(user.account)
          }
        },
      )
      const [a, b, c, d] = users as [User, User, User, User]
      await scenario(
        'all remaining routes: WS grant and real file/image/avatar uploads',
        async () => {
          await activate(a)
          const grant = await api.call('api/user/issue_ws_token', {})
          expect(grant.token).toBeTruthy()
          expect(Number(grant.expire)).toBeGreaterThan(Date.now() / 1000)
          const png = Uint8Array.from(
            atob(
              'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGNg+M/wHwAEAQH/cetH5QAAAABJRU5ErkJggg==',
            ),
            (c) => c.charCodeAt(0),
          )
          for (const endpoint of [
            'api/oss/upload_file',
            'api/oss/upload_image',
            'api/oss/upload_avatar',
          ] as const) {
            const form = new FormData()
            form.append('file', new File([png], 'qa-pixel.png', { type: 'image/png' }))
            const uploaded = await api.call(endpoint, form)
            expect(uploaded.resource_id).toBeTruthy()
            const resolved = await api.call('api/oss/resolve', {
              resource_id: uploaded.resource_id,
            })
            const response = await fetch(resolved.url)
            expect(response.ok).toBe(true)
            expect(new Uint8Array(await response.arrayBuffer())).toEqual(png)
          }
        },
      )
      await scenario(
        'exact unread counts: public/private, partial read, delete, recall and clear',
        async () => {
          await activate(a)
          const created = await api.call('api/group/create', {
            conv_name: 'Unread matrix ' + accountPrefix,
            member_uids: [b.session.uid, c.session.uid],
          })
          const id = created.conversation.conv_id
          groups.set(id, a)
          const ctx = { conv_id: id, conv_type: 2 }
          await until(async () => {
            const status = await api.call('api/group/member_task_status', { conv_id: id })
            return status.pending_count === 0 && status.failed_count === 0
          })
          async function as(user: User) {
            if (active) active.session = api.sessions.read() || active.session
            active = user
            api.sessions.write(user.session)
          }
          async function counts(user: User, expected: number) {
            await as(user)
            await until(async () => {
              const page = await api.call('api/conversation/details', { conv_ids: [id] })
              const total = await api.call('api/conversation/unread_count')
              return (
                Number(page.items?.[0]?.unread_count) === expected &&
                Number(total.unread_count) === expected
              )
            })
          }
          async function send(content: string, visible?: string[]) {
            await as(a)
            const cli = crypto.randomUUID()
            await api.call('api/msg/send', {
              ...ctx,
              cli_msg_id: cli,
              msg_type: 1,
              body: JSON.stringify({ content }),
              ...(visible ? { visible_uids: visible } : {}),
            })
            let message!: Message
            await until(async () => {
              const page = await api.call('api/history/list', ctx)
              message = page.items?.find((m) => m.cli_msg_id === cli)!
              return message
            })
            return message
          }
          // Establish a clean baseline after system member notifications.
          for (const user of [a, b, c]) {
            await as(user)
            await api.call('api/conversation/clear', ctx)
          }
          const first = await send('matrix public one')
          const secret = await send('matrix private', [b.session.uid])
          const last = await send('matrix public two')
          await api.call('api/msg/update', {
            ...ctx,
            msg_seq: first.msg_seq,
            expected_change_seq: first.change_seq,
            request_uuid: crypto.randomUUID(),
            body: JSON.stringify({ content: 'matrix public one edited' }),
          })
          await until(async () =>
            (await api.call('api/history/list', ctx)).items?.some(
              (m) => m.msg_seq === first.msg_seq && m.body.includes('matrix public one edited'),
            ),
          )
          await expect(
            api.call('api/msg/update', {
              ...ctx,
              msg_seq: first.msg_seq,
              expected_change_seq: first.change_seq,
              request_uuid: crypto.randomUUID(),
              body: JSON.stringify({ content: 'stale edit' }),
            }),
          ).rejects.toMatchObject({ code: 2409 })
          await counts(a, 0)
          await counts(b, 3)
          await counts(c, 2)
          const hidden = await api.call('api/history/list', ctx)
          expect(hidden.items.some((m) => m.msg_seq === secret.msg_seq)).toBe(false)
          await as(b)
          await api.call('api/msg/mark_read', {
            ...ctx,
            read_seq: first.msg_seq,
            request_uuid: crypto.randomUUID(),
          })
          await counts(b, 2)
          await api.call('api/msg/delete', {
            ...ctx,
            msg_seq: secret.msg_seq,
            request_uuid: crypto.randomUUID(),
          })
          await counts(b, 1)
          await counts(c, 2)
          await as(a)
          await api.call('api/msg/recall', {
            ...ctx,
            msg_seq: last.msg_seq,
            request_uuid: crypto.randomUUID(),
          })
          await counts(b, 0)
          await counts(c, 1)
          await as(c)
          await api.call('api/conversation/clear', ctx)
          await counts(c, 0)
          expect(
            (await api.call('api/conversation/details', { conv_ids: [id] })).items[0]?.last,
          ).toBeNull()
          expect((await api.call('api/history/list', ctx)).items || []).toEqual([])
          await send('matrix after clear')
          await counts(b, 1)
          await counts(c, 1)
          const after = await api.call('api/history/list', ctx)
          expect(after.items).toHaveLength(1)
          expect(after.items[0]?.body).toContain('matrix after clear')
          await as(a)
          const burstIDs: string[] = Array.from({ length: 25 }, () => crypto.randomUUID())
          const commands = burstIDs.map((cli_msg_id) => ({
            ...ctx,
            cli_msg_id,
            msg_type: 1,
            body: JSON.stringify({ content: 'concurrent ' + cli_msg_id }),
          }))
          // Two identical submissions per UUID must create just one stored message.
          await Promise.all(
            commands.flatMap((command) => [
              api.call('api/msg/send', command),
              api.call('api/msg/send', command),
            ]),
          )
          await counts(a, 0)
          await counts(b, 26)
          await counts(c, 26)
          const burst = await api.call('api/history/list', { ...ctx, limit: 100 })
          const storedIDs = burst.items
            .filter((m) => burstIDs.includes(m.cli_msg_id || ''))
            .map((m) => m.cli_msg_id)
          expect(storedIDs).toHaveLength(25)
          expect(new Set(storedIDs).size).toBe(25)
          await as(a)
          await expect(
            api.call('api/msg/send', {
              ...commands[0]!,
              body: JSON.stringify({ content: 'changed duplicate payload' }),
            }),
          ).rejects.toMatchObject({ code: 2409 })
          await api.call('api/msg/recall', {
            ...ctx,
            msg_seq: secret.msg_seq,
            request_uuid: crypto.randomUUID(),
          })
          await until(async () => {
            const page = await api.call('api/history/list', { ...ctx, limit: 100 })
            return page.items?.some((m) => m.ref_seq === secret.msg_seq && m.msg_type === 11)
          })
          await counts(b, 26)
          const deleted = await api.call('api/history/list', { ...ctx, limit: 100 })
          expect(
            deleted.items.some((m) => m.msg_seq === secret.msg_seq || m.ref_seq === secret.msg_seq),
          ).toBe(false)
          await counts(c, 26)
          const paged = new Set<string>()
          let cursor = '0'
          for (let pageNumber = 0; pageNumber < 10; pageNumber++) {
            const page = await api.call('api/history/list', { ...ctx, seq: cursor, limit: 7 })
            for (const message of page.items || []) {
              expect(paged.has(message.msg_seq)).toBe(false)
              paged.add(message.msg_seq)
            }
            if (!page.has_more) break
            expect(page.next_seq).not.toBe(cursor)
            cursor = page.next_seq
            expect(pageNumber).toBeLessThan(9)
          }
          expect(paged.size).toBe(26)
          await as(a)
          await api.call('api/group/dissolve', { conv_id: id })
          groups.delete(id)
        },
      )
      await scenario(
        'membership boundaries: history on/off, outsider, late join, removed member and private pins',
        async () => {
          async function as(user: User) {
            if (active) active.session = api.sessions.read() || active.session
            active = user
            api.sessions.write(user.session)
          }
          for (const history_visible of [false, true]) {
            await activate(a)
            const created = await api.call('api/group/create', {
              conv_name: 'Boundary ' + history_visible + accountPrefix,
              member_uids: [b.session.uid, c.session.uid],
            })
            const id = created.conversation.conv_id
            groups.set(id, a)
            const ctx = { conv_id: id, conv_type: 2 }
            await until(
              async () =>
                (await api.call('api/group/member_task_status', { conv_id: id })).pending_count ===
                0,
            )
            await api.call('api/group/update_config', {
              conv_id: id,
              history_visible,
              join_policy: 0,
            })
            async function send(content: string, visible_uids?: string[]) {
              await as(a)
              const cli_msg_id = crypto.randomUUID()
              await api.call('api/msg/send', {
                ...ctx,
                cli_msg_id,
                msg_type: 1,
                body: JSON.stringify({ content }),
                ...(visible_uids ? { visible_uids } : {}),
              })
              let found!: Message
              await until(async () => {
                found = (await api.call('api/history/list', { ...ctx, limit: 100 })).items?.find(
                  (m) => m.cli_msg_id === cli_msg_id,
                )!
                return found
              })
              return found
            }
            const old = await send('before late join')
            const secret = await send('private before late join', [b.session.uid])
            await api.call('api/msg/pin', {
              ...ctx,
              msg_seq: secret.msg_seq,
              request_uuid: crypto.randomUUID(),
            })
            await until(
              async () => (await api.call('api/history/pinned_list', ctx)).items?.length > 0,
            )
            await as(d)
            await expect(api.call('api/history/list', ctx)).rejects.toMatchObject({ code: 2703 })
            await expect(
              api.call('api/msg/send', {
                ...ctx,
                cli_msg_id: crypto.randomUUID(),
                msg_type: 1,
                body: JSON.stringify({ content: 'outsider forbidden' }),
              }),
            ).rejects.toMatchObject({ code: 2703 })
            await api.call('api/group/send_request', { conv_id: id })
            const joined = await api.call('api/history/list', { ...ctx, limit: 100 })
            expect((joined.items || []).some((m) => m.msg_seq === old.msg_seq)).toBe(
              history_visible,
            )
            expect((joined.items || []).some((m) => m.msg_seq === secret.msg_seq)).toBe(false)
            await as(a)
            await api.call('api/group/add_admin', {
              conv_id: id,
              target_uid: d.session.uid,
              admin_rights: 63,
            })
            await as(d)
            const elevated = await api.call('api/history/list', { ...ctx, limit: 100 })
            expect((elevated.items || []).some((m) => m.msg_seq === secret.msg_seq)).toBe(false)
            expect((await api.call('api/history/pinned_list', ctx)).items || []).toEqual([])
            await expect(
              api.call('api/history/reader_list', { ...ctx, msg_seq: secret.msg_seq }),
            ).rejects.toMatchObject({ code: 2404 })
            await expect(
              api.call('api/msg/forward', {
                ...ctx,
                cli_msg_id: crypto.randomUUID(),
                items: [{ conv_id: ctx.conv_id, srv_msg_id: secret.srv_msg_id }],
              }),
            ).rejects.toMatchObject({ code: 2703 })
            await expect(
              api.call('api/msg/send', {
                ...ctx,
                cli_msg_id: crypto.randomUUID(),
                msg_type: 1,
                reply_seq: secret.msg_seq,
                body: JSON.stringify({ content: 'forbidden private reply' }),
              }),
            ).rejects.toMatchObject({ code: 2703 })
            await expect(
              api.call('api/msg/update', {
                ...ctx,
                msg_seq: secret.msg_seq,
                expected_change_seq: secret.change_seq,
                request_uuid: crypto.randomUUID(),
                body: JSON.stringify({ content: 'forbidden edit' }),
              }),
            ).rejects.toMatchObject({ code: 2703 })
            const before = await api.call('api/conversation/details', { conv_ids: [id] })
            const baseline = Number(before.items[0]!.unread_count)
            expect(before.items[0]?.last?.msg_seq).not.toBe(secret.msg_seq)
            const next = await send('after late join public')
            await send('after late join private', [b.session.uid])
            await as(d)
            await until(
              async () =>
                Number(
                  (await api.call('api/conversation/details', { conv_ids: [id] })).items[0]
                    ?.unread_count,
                ) ===
                baseline + 1,
            )
            const summary = await api.call('api/conversation/details', { conv_ids: [id] })
            expect(summary.items[0]?.last?.msg_seq).toBe(next.msg_seq)
            const visible = await api.call('api/history/list', { ...ctx, limit: 100 })
            expect(visible.items.some((m) => m.msg_seq === next.msg_seq)).toBe(true)
            expect(visible.items.some((m) => m.body.includes('after late join private'))).toBe(
              false,
            )
            await as(a)
            await api.call('api/group/add_admin', {
              conv_id: id,
              target_uid: b.session.uid,
              admin_rights: 63,
            })
            await as(b)
            const adminHistory = await api.call('api/history/list', { ...ctx, limit: 100 })
            expect(adminHistory.items.some((m) => m.msg_seq === secret.msg_seq)).toBe(true)
            await as(c)
            const memberHistory = await api.call('api/history/list', { ...ctx, limit: 100 })
            expect(memberHistory.items.some((m) => m.msg_seq === secret.msg_seq)).toBe(false)
            await as(a)
            await api.call('api/group/remove_member', { conv_id: id, target_uid: c.session.uid })
            await as(c)
            await expect(api.call('api/history/list', ctx)).rejects.toMatchObject({ code: 2703 })
            await expect(api.call('api/history/pinned_list', ctx)).rejects.toMatchObject({
              code: 2703,
            })
            const removed = await api.call('api/conversation/details', { conv_ids: [id] })
            expect(removed.items || []).toEqual([])
            expect(removed.removed_ids).toContain(id)
            await api.call('api/group/send_request', { conv_id: id })
            const rejoined = await api.call('api/history/list', { ...ctx, limit: 100 })
            expect((rejoined.items || []).some((m) => m.msg_seq === next.msg_seq)).toBe(
              history_visible,
            )
            expect((rejoined.items || []).some((m) => m.msg_seq === secret.msg_seq)).toBe(false)
            const newMessage = await send('after rejoin public')
            await as(c)
            const restored = await api.call('api/history/list', { ...ctx, limit: 100 })
            expect(restored.items.some((m) => m.msg_seq === newMessage.msg_seq)).toBe(true)
            await as(a)
            await api.call('api/group/dissolve', { conv_id: id })
            groups.delete(id)
          }
        },
      )
      await activate(a)
      await scenario(
        'profile, false/zero/empty settings, account and phone searches, and privacy rejection',
        async () => {
          const vm = await settings()
          await vm.setConfig('notify_preview', false)
          expect(vm.config.notify_preview).toBe(false)
          await vm.setConfig('friend_policy', 0)
          expect(vm.config.friend_policy).toBe(0)
          await vm.setConfig('friend_policy', 1)
          await vm.setConfig('allow_phone_search', false)
          await activate(b)
          let cp = await contacts()
          cp.searchMode = 'account'
          cp.search = a.account
          await cp.find()
          expect(cp.result?.uid).toBe(a.session.uid)
          cp.searchMode = 'phone'
          cp.search = a.phone
          await cp.find()
          expect(cp.result).toBeNull()
          await activate(a)
          const settingsA = await settings()
          await settingsA.setConfig('allow_phone_search', true)
          settingsA.editProfile()
          await action({ bio: '' })
          expect(chat.profile?.bio).toBe('')
          await activate(b)
          cp = await contacts()
          cp.searchMode = 'phone'
          cp.search = a.phone
          await cp.find()
          expect(cp.result?.uid).toBe(a.session.uid)
        },
      )
      async function requestFriend(from: User, to: User, accept: boolean) {
        await activate(from)
        const cp = await contacts()
        cp.request(to.session.uid)
        await action({ request_msg: 'QA request' })
        await activate(to)
        const received = await loadPage('api/friend/request_list', { sent: false }, '0')
        const req = received.items.find(
          (row) => row.sender_uid === from.session.uid && row.status === 0,
        )!
        expect(req).toBeTruthy()
        const receiver = await mount(FriendNotifications, 'FriendNotifications')
        await receiver.handle(req, accept)
        if (accept) expect(chat.friends.some((f) => f.friend_uid === from.session.uid)).toBe(true)
      }
      await scenario(
        'friend applications: reject, reapply, accept; sender history and private conversation',
        async () => {
          await requestFriend(a, b, false)
          await requestFriend(a, b, true)
          await activate(a)
          const sent = await loadPage('api/friend/request_list', { sent: true }, '0')
          expect(sent.items.length).toBeGreaterThan(0)
          const cp = await contacts()
          const friend = chat.friends.find((f) => f.friend_uid === b.session.uid)!
          await cp.friendDetail(friend)
          await action({ remark: 'QA remark' })
          expect(chat.friends[0]?.remark).toBe('QA remark')
          await cp.friendDetail(chat.friends[0])
          await action({ remark: '' })
          expect(chat.friends[0]?.remark).toBe('')
          const openedFriend = chat.friends[0]!
          await cp.openFriend(openedFriend)
          privateID = chat.selected!.conversation.conv_id
          expect(chat.selected?.conversation.conv_type).toBe(1)
          // The contact already carries its conversation ID. The public open
          // endpoint must return that same ID when explicitly called again.
          const reopened = await api.call('api/friend/open_conversation', {
            target_uid: openedFriend.friend_uid,
          })
          expect(reopened.conv_id).toBe(privateID)
        },
      )
      await scenario(
        'blacklist restricts friend requests, preserves existing conversation access and can be removed',
        async () => {
          const cp = await contacts()
          cp.friendAction(chat.friends[0], true)
          await action()
          await activate(b)
          await chat.openConversation(privateID, 1, 'QA blocked peer')
          await chat.send('existing chat remains available under blacklist policy')
          await vi.waitFor(() => expect(chat.pending.at(-1)?.state).toBe('accepted'))
          const blockedContact = await contacts()
          blockedContact.request(a.session.uid)
          await action({}, false)
          closeAction()
          await activate(a)
          const list = await loadPage('api/friend/blocked_list', undefined, '0')
          expect(list.items.some((r) => r.blocked_uid === b.session.uid)).toBe(true)
          const vm = await settings()
          vm.unblock(b.session.uid)
          await action()
          expect((await loadPage('api/friend/blocked_list', undefined, '0')).items).toEqual([])
        },
      )
      await scenario(
        'create group with invited friend; invalid empty name and no duplicate submit',
        async () => {
          let create!: () => void
          const Host = defineComponent({
            name: 'CreateGroupHost',
            setup() {
              create = useCreateGroup(() => {}).createGroup
              return () => h('div')
            },
          })
          await mount(Host, 'CreateGroupHost')
          create()
          await action({}, false)
          expect(actionDialog.error).toContain('群聊名称')
          Object.assign(actionDialog.values, {
            conv_name: 'QA scenario group',
            member_uids: [b.session.uid],
            about: 'temporary',
          })
          const creating = submitAction()
          expect(await submitAction()).toBe(false)
          expect(await creating).toBe(true)
          main = chat.selected!.conversation.conv_id
          groups.set(main, a)
          await until(async () => {
            const status = await api.call('api/group/member_task_status', {
              conv_id: chat.selected!.conversation.conv_id,
            })
            return status.pending_count === 0 && status.failed_count === 0
          })
          await chat.refreshGroup(chat.selected!.conversation.conv_id)
          expect(chat.selected?.conversation.member_count).toBe(2)
          const smallGroupMentions = await api.call('api/group/member_search', {
            conv_id: main,
            keyword: '',
          })
          expect(smallGroupMentions.items.map((member) => member.member_uid)).toEqual([b.session.uid])
          expect(smallGroupMentions.can_mention_all).toBe(true)
          await activate(b)
          expect((await api.call('api/group/member_search', { conv_id: main, keyword: '' })).can_mention_all).toBe(false)
          await activate(a)
          const g = await group(main)
          expect(g.owner).toBe(true)
          await g.creationProgress()
          expect(actionDialog.action?.title).toBe('成员任务进度')
          expect(actionDialog.action?.description).toContain(
            '已处理 1 人，待处理 0 人，未加入 0 人',
          )
          closeAction()
          g.edit()
          await action({ conv_name: 'QA scenario renamed', about: '', avatar: '' })
          expect(g.group.conv_name).toBe('QA scenario renamed')
          g.editNotice()
          await action({ content: 'QA notice' })
          expect(g.notice.content).toBe('QA notice')
          g.editNotice()
          await action({ content: '' })
          expect(g.notice.content).toBe('')
          await g.updateConfig('search_enabled', true)
          expect(g.config.search_enabled).toBe(1)
          await g.updateConfig('history_visible', true)
          expect(g.config.history_visible).toBe(1)
          // Zero and false must remain explicit writes, not omitted fields.
          await g.updateConfig('join_policy', 0)
          expect(g.config.join_policy).toBe(0)
          await g.updateConfig('join_policy', 1)
        },
      )
      await scenario(
        'real group search pagination: 51 groups, merged pages, duplicate click and empty search',
        async () => {
          const keyword = 'QA page ' + accountPrefix
          phase = 'setup'
          try {
            for (let index = 0; index < 51; index++) {
              const created = await api.call('api/group/create', {
                conv_name: keyword + ' ' + index,
              })
              groups.set(created.conversation.conv_id, a)
              await api.call('api/group/update_config', {
                conv_id: created.conversation.conv_id,
                search_enabled: true,
              })
            }
          } finally {
            phase = 'component'
          }
          const cp = await contacts()
          cp.searchMode = 'group'
          cp.search = keyword
          await cp.find()
          expect(cp.result.items).toHaveLength(50)
          expect(cp.result.has_more).toBe(true)
          const before = calls.filter((c) => c.endpoint === 'api/group/search').length
          const more = cp.find(true)
          await cp.find(true)
          await more
          expect(calls.filter((c) => c.endpoint === 'api/group/search')).toHaveLength(before + 1)
          expect(new Set(cp.result.items.map((g: any) => g.conv_id)).size).toBe(51)
          expect(cp.result.has_more).toBe(false)
          cp.search = keyword + ' missing'
          await cp.find()
          expect(cp.result.items || []).toEqual([])
        },
      )
      await scenario(
        'group discovery, rejected application, reapply and approval through displayed controls',
        async () => {
          await activate(c)
          const cp = await contacts()
          cp.searchMode = 'group'
          cp.search = 'QA scenario renamed'
          await cp.find()
          expect(cp.result.items.some((g: any) => g.conv_id === main)).toBe(true)
          cp.request(main, true)
          await action()
          await activate(a)
          let rows = await loadPage('api/group/request_list', { conv_id: main }, '0')
          let req = rows.items.find((r) => r.applicant_uid === c.session.uid && r.status === 0)!
          expect(req).toBeTruthy()
          let g = await group(main)
          g.tab = 'requests'
          await nextTick()
          await until(() =>
            [...document.querySelectorAll('button')].some((x) => x.textContent?.trim() === '同意'),
          )
          await until(() =>
            [...document.querySelectorAll('button')].some((x) => x.textContent?.trim() === '拒绝'),
          )
          const button = [...document.querySelectorAll<HTMLButtonElement>('button')].find(
            (x) => x.textContent?.trim() === '拒绝',
          )!
          expect(button).toBeTruthy()
          button.click()
          await action({ handle_msg: 'try again' })
          await activate(c)
          const again = await contacts()
          again.request(main, true)
          await action()
          await activate(a)
          rows = await loadPage('api/group/request_list', { conv_id: main }, '0')
          req = rows.items.find((r) => r.applicant_uid === c.session.uid && r.status === 0)!
          expect(req).toBeTruthy()
          g = await group(main)
          g.tab = 'requests'
          await nextTick()
          await until(() =>
            [...document.querySelectorAll('button')].some((x) => x.textContent?.trim() === '同意'),
          )
          const accept = [...document.querySelectorAll<HTMLButtonElement>('button')].find(
            (x) => x.textContent?.trim() === '同意',
          )!
          expect(accept).toBeTruthy()
          accept.click()
          await action()
          expect(
            (await loadPage('api/group/member_list', { conv_id: main }, '0')).items.some(
              (r) => r.member_uid === c.session.uid,
            ),
          ).toBe(true)
          g.invite()
          await action({ member_uids: [d.session.uid] })
          await until(
            async () =>
              (await api.call('api/group/member_task_status', { conv_id: main })).pending_count ===
              0,
          )
          await g.load()
          expect(g.group.member_count).toBe(4)
          await g.memberDetail(d.session.uid)
        },
      )
      await scenario(
        'member picker and inline mentions: bounded server search, private visibility and @all',
        async () => {
          let composer!: ReturnType<typeof useComposer>
          const Host = defineComponent({
            name: 'MemberComposerHost',
            setup() {
              composer = useComposer(ref(null))
              return () => h('div')
            },
          })
          async function openPicker() {
            await mount(Host, 'MemberComposerHost')
            composer.share('private_message')
            await until(() => document.querySelectorAll('.group-member-option').length > 0)
          }
          async function choose(uid: string) {
            const option = [...document.querySelectorAll<HTMLElement>('.group-member-option')].find(
              (row) => row.textContent?.includes(uid),
            )!
            expect(option).toBeTruthy()
            option.click()
            await nextTick()
          }
          await activate(a)
          await chat.openConversation(main, 2, 'Picker QA')
          const initialMentions = await api.call('api/group/member_search', {
            conv_id: main,
            keyword: '',
          })
          expect(initialMentions.items.length).toBeLessThanOrEqual(20)
          expect(initialMentions.items.some((member) => member.member_uid === a.session.uid)).toBe(false)
          expect(initialMentions.can_mention_all).toBe(true)
          const matchedMentions = await api.call('api/group/member_search', {
            conv_id: main,
            keyword: b.session.uid,
          })
          expect(matchedMentions.items.map((member) => member.member_uid)).toContain(b.session.uid)
          expect(matchedMentions.items.length).toBeLessThanOrEqual(20)
          await openPicker()
          const before = calls.filter((call) => call.endpoint === 'api/group/member_list').length
          const search = document.querySelector<HTMLInputElement>(
            'input[placeholder="搜索群昵称、备注、昵称或 UID"]',
          )!
          search.value = b.session.uid
          search.dispatchEvent(new Event('input', { bubbles: true }))
          await nextTick()
          expect(document.querySelectorAll('.group-member-option')).toHaveLength(1)
          expect(calls.filter((call) => call.endpoint === 'api/group/member_list')).toHaveLength(
            before,
          )
          await choose(b.session.uid)
          const privateText = 'picker private ' + accountPrefix
          await action({ content: privateText })
          await until(async () => {
            await chat.loadHistory(true)
            return chat.messages.some((m) => m.body.includes(privateText))
          })
          await activate(b)
          await chat.openConversation(main, 2, 'Picker recipient')
          expect(chat.messages.some((m) => m.body.includes(privateText))).toBe(true)
          await activate(c)
          await chat.openConversation(main, 2, 'Picker non-recipient')
          expect(chat.messages.some((m) => m.body.includes(privateText))).toBe(false)
          await activate(a)
          await chat.openConversation(main, 2, 'Picker QA')
          await mount(Host, 'MemberComposerHost')
          composer.draft.value = '@'
          composer.mentionTrigger.value = { start: 0, end: 1, query: '' }
          await composer.selectMention({ uid: b.session.uid, name: 'Scenario QA 1' })
          composer.draft.value += '@'
          const secondAt = composer.draft.value.length - 1
          composer.mentionTrigger.value = { start: secondAt, end: secondAt + 1, query: '' }
          await composer.selectMention({ uid: c.session.uid, name: 'Scenario QA 2' })
          const mentioned = [b.session.uid, c.session.uid]
          const mentionText = 'picker mentions ' + accountPrefix
          composer.draft.value += mentionText
          await composer.send()
          await until(async () => {
            await chat.loadHistory(true)
            return chat.messages.some((m) => m.body.includes(mentionText))
          })
          const body = JSON.parse(chat.messages.find((m) => m.body.includes(mentionText))!.body)
          expect(body.mentions.map((mention: { uid: string }) => mention.uid)).toEqual(mentioned)
          composer.draft.value = '@'
          composer.mentionTrigger.value = { start: 0, end: 1, query: '' }
          await composer.selectMention({ uid: '0', name: '所有人' })
          const allText = 'picker all ' + accountPrefix
          composer.draft.value += allText
          await composer.send()
          await until(async () => {
            await chat.loadHistory(true)
            return chat.messages.some((m) => m.body.includes(allText))
          })
          expect(
            JSON.parse(chat.messages.find((m) => m.body.includes(allText))!.body).mentions,
          ).toEqual([{ uid: '0', display_name: '所有人', offset: 0, length: 4 }])
          await activate(b)
          await chat.openConversation(main, 2, 'Picker ordinary member')
          expect((await api.call('api/group/member_search', { conv_id: main, keyword: '' })).can_mention_all).toBe(false)
          await activate(a)
          const groupSettings = await group(main)
          expect(groupSettings.config?.mention_all_policy).toBe(0)
          ;[...document.querySelectorAll<HTMLElement>('.n-tabs-tab')]
            .find((tab) => tab.textContent?.includes('群设置'))!
            .click()
          await nextTick()
          expect(document.body.textContent).toContain('@所有人权限')
          await groupSettings.updateConfig('mention_all_policy', 1)
          expect(groupSettings.config?.mention_all_policy).toBe(1)
          await activate(b)
          await chat.openConversation(main, 2, 'Picker ordinary member')
          expect((await api.call('api/group/member_search', { conv_id: main, keyword: '' })).can_mention_all).toBe(true)
          await mount(Host, 'MemberComposerHost')
          composer.draft.value = '@'
          composer.mentionTrigger.value = { start: 0, end: 1, query: '' }
          await composer.selectMention({ uid: '0', name: '所有人' })
          const ordinaryAllText = 'ordinary member all ' + accountPrefix
          composer.draft.value += ordinaryAllText
          await composer.send()
          await until(async () => {
            await chat.loadHistory(true)
            return chat.messages.some((message) => message.body.includes(ordinaryAllText))
          })
        },
      )
      await scenario(
        'administrator rights 0/4/8/16/32/63: controls and service rejection agree',
        async () => {
          await activate(a)
          const initialOwner = await group(main)
          initialOwner.memberAction('add_admin', { member_uid: c.session.uid })
          await action({ admin_rights: 63 })
          for (const rights of [0, 4, 8, 16, 32, 63]) {
            await activate(a)
            const owner = await group(main)
            owner.memberAction('add_admin', { member_uid: b.session.uid })
            await action({ admin_rights: rights })
            await activate(b)
            const admin = await group(main)
            expect(admin.canEdit).toBe(Boolean(rights & 8))
            expect(admin.canApprove).toBe(Boolean(rights & 4))
            expect(admin.canModerate).toBe(Boolean(rights & 32))
            expect(admin.owner).toBe(false)
            expect(document.body.textContent?.includes('编辑群资料')).toBe(Boolean(rights & 8))
            expect(document.body.textContent?.includes('全员禁言')).toBe(Boolean(rights & 32))
            expect(document.body.textContent?.includes('入群申请')).toBe(Boolean(rights & 4))
            admin.edit()
            await action({ about: 'rights ' + rights }, Boolean(rights & 8))
            closeAction()
            admin.memberAction('mute_member', { member_uid: d.session.uid })
            await action({ minutes: 0 }, Boolean(rights & 32))
            closeAction()
            if (rights & 32) {
              admin.memberAction('unmute_member', { member_uid: d.session.uid })
              await action()
            }
            admin.memberAction('add_admin', { member_uid: c.session.uid })
            await action({ admin_rights: 4 }, false)
            closeAction()
            for (const target of [a, b, c]) {
              admin.memberAction('remove_member', { member_uid: target.session.uid })
              await action({}, false)
              closeAction()
            }
          }
          await activate(a)
          const owner = await group(main)
          owner.memberAction('remove_admin', { member_uid: b.session.uid })
          await action()
          owner.memberAction('remove_admin', { member_uid: c.session.uid })
          await action()
          await activate(b)
          const member = await group(main)
          expect(member.canModerate).toBe(false)
          expect(member.canEdit).toBe(false)
          member.nickname()
          await action({ nickname: 'QA member alias' })
          expect(member.self.alias).toBe('QA member alias')
          member.nickname()
          await action({ nickname: '' })
          expect(member.self.alias).toBe('')
        },
      )
      await scenario('member and global mute restrictions, expiry and restoration', async () => {
        await activate(a)
        const owner = await group(main)
        owner.memberAction('mute_member', { member_uid: c.session.uid })
        await action({ minutes: 0 })
        await activate(c)
        await chat.openConversation(main, 2, 'QA group')
        await chat.send('must be denied')
        await vi.waitFor(() => expect(chat.pending.at(-1)?.state).toBe('failed'))
        await activate(a)
        let g = await group(main)
        g.memberAction('unmute_member', { member_uid: c.session.uid })
        await action()
        g.memberAction('mute_member', { member_uid: c.session.uid })
        await action({ minutes: 0.005 })
        await activate(c)
        await sleep(350)
        await chat.openConversation(main, 2, 'QA group')
        await chat.send('expired mute permits sending')
        await vi.waitFor(() => expect(chat.pending.at(-1)?.state).toBe('accepted'))
        await activate(a)
        g = await group(main)
        await g.muteAll(true)
        expect(Number(g.group.permissions) & 3).toBe(3)
        await activate(c)
        await chat.openConversation(main, 2, 'QA group')
        await chat.send('global denied')
        await vi.waitFor(() => expect(chat.pending.at(-1)?.state).toBe('failed'))
        await activate(a)
        g = await group(main)
        await g.muteAll(false)
        expect(Number(g.group.permissions) & 3).toBe(0)
      })
      let actions: ReturnType<typeof useChatActions>
      async function chatActions() {
        const Host = defineComponent({
          name: 'ActionsHost',
          setup() {
            actions = useChatActions()
            return () => h('div')
          },
        })
        await mount(Host, 'ActionsHost')
        return actions!
      }
      let original: Message
      await scenario(
        'real messages: send, read, edit, pin/unpin, forward, delete and recall',
        async () => {
          await activate(a)
          await chat.openConversation(main, 2, 'QA group')
          await chat.send('original UI scenario')
          await until(async () => {
            await chat.loadHistory(true)
            return chat.messages.some((m) => m.body.includes('original UI scenario'))
          })
          original = chat.messages.find((m) => m.body.includes('original UI scenario'))!
          let ac = await chatActions()
          ac.messageAction('update', original)
          await action({ content: 'edited UI scenario' })
          await until(async () => {
            await chat.loadHistory(true)
            return chat.messages.some((m) => m.body.includes('edited UI scenario'))
          })
          original = chat.messages.find((m) => m.body.includes('edited UI scenario'))!
          ac.messageAction('pin', original)
          await action()
          await until(
            async () =>
              (await loadPage('api/history/pinned_list', { conv_id: main, conv_type: 2 }, '0'))
                .items.length > 0,
          )
          ac.messageAction('unpin', original)
          await action()
          await until(
            async () =>
              (await loadPage('api/history/pinned_list', { conv_id: main, conv_type: 2 }, '0'))
                .items.length === 0,
          )
          const targets = [
            {
              conv_id: privateID,
              conv_type: 1,
              label: 'QA friend',
            },
          ]
          const accepted = await forwardBatch(
            targets,
            crypto.randomUUID(),
            [original],
            'QA forwarded',
            pb_msg.ForwardMode.FORWARD_MODE_MERGED,
            () => true,
          )
          expect(accepted).toBe(true)
          await activate(b)
          await chat.openConversation(main, 2, 'QA group')
          await until(async () => {
            await chat.loadHistory(true)
            return chat.messages.some((m) => m.msg_seq === original.msg_seq)
          })
          await chat.markRead()
          await sleep(250)
          await activate(a)
          const readers = await loadPage(
            'api/history/reader_list',
            { conv_id: main, conv_type: 2, msg_seq: original.msg_seq },
            '0',
          )
          expect(readers.items.some((r) => r.uid === b.session.uid)).toBe(true)
          await activate(b)
          await chat.openConversation(main, 2, 'QA group')
          ac = await chatActions()
          ac.messageAction('delete', original)
          await action()
          await until(async () => {
            await chat.sync(false)
            return !chat.messages.some((m) => m.msg_seq === original.msg_seq)
          })
          await activate(a)
          await chat.openConversation(main, 2, 'QA group')
          ac = await chatActions()
          ac.messageAction('recall', original)
          await action()
          await until(async () => {
            await chat.sync(false)
            return chat.messages.some((m) => m.msg_seq === original.msg_seq && m.status === 1)
          })
        },
      )
      await scenario('conversation commands, totals, clearing and filtered history', async () => {
        const ac = await chatActions()
        for (const name of ['pin', 'unpin', 'mute', 'unmute', 'mark_unread']) {
          await ac.conversationAction(name)
          if (name === 'pin' || name === 'unpin')
            expect(Boolean(chat.selected?.settings.pinned_order)).toBe(name === 'pin')
          if (name === 'mute' || name === 'unmute')
            expect(Number(chat.selected?.settings.mute_until_ts) > 0).toBe(name === 'mute')
        }
        await ac.queryUnreadCount()
        expect(actionDialog.action?.title).toBe('未读消息总数')
        closeAction()
        await ac.conversationAction('clear')
        await action()
        expect(chat.messages).toHaveLength(0)
        await chat.loadHistory(true)
        expect(chat.messages).toHaveLength(0)
      })
      await scenario(
        'ownership transfer, owner downgrade, leave, removal and dissolved group rejection',
        async () => {
          let g = await group(main)
          g.memberAction('transfer_ownership', { member_uid: b.session.uid })
          await action()
          groups.set(main, b)
          expect(g.owner).toBe(false)
          g.leave()
          await action()
          expect(chat.groups.some((g) => g.conv_id === main)).toBe(false)
          await activate(b)
          g = await group(main)
          g.memberAction('remove_member', { member_uid: d.session.uid })
          await action()
          await activate(d)
          const forbidden = await mount(GroupPanel, 'GroupPanel', { id: main })
          await until(() => forbidden.error)
          expect(forbidden.group).toBeNull()
          await activate(b)
          g = await group(main)
          g.leave(true)
          await action()
          groups.delete(main)
          expect(chat.groups.some((g) => g.conv_id === main)).toBe(false)
        },
      )
      await scenario('friend deletion and incremental tombstone', async () => {
        await activate(a)
        const cp = await contacts()
        cp.friendAction(
          chat.friends.find((f) => f.friend_uid === b.session.uid),
          false,
        )
        await action()
        expect(chat.friends.some((f) => f.friend_uid === b.session.uid)).toBe(false)
      })
      await scenario(
        'friend permissions: reject, approval and direct addition cannot be bypassed',
        async () => {
          const sender = users[6]!,
            target = users[7]!
          for (const policy of [2, 1, 0]) {
            await activate(target)
            const preferences = await settings()
            await preferences.setConfig('friend_policy', policy)
            expect(preferences.config.friend_policy).toBe(policy)
            await activate(sender)
            const cp = await contacts()
            cp.request(target.session.uid)
            await action({ request_msg: 'permission matrix' }, policy !== 2)
            closeAction()
            const relation = await api.call('api/friend/relation', {
              target_uid: target.session.uid,
            })
            expect(relation.is_friend).toBe(policy === 0)
            if (policy === 2) {
              await expect(
                api.call('api/friend/send_request', { target_uid: target.session.uid }),
              ).rejects.toMatchObject({ code: 3403 })
            }
            if (policy === 1) {
              await activate(target)
              const requests = await loadPage('api/friend/request_list', { sent: false }, '0')
              const pending = requests.items.find(
                (r) => r.sender_uid === sender.session.uid && r.status === 0,
              )!
              expect(pending).toBeTruthy()
              const receiver = await mount(FriendNotifications, 'FriendNotifications')
              await receiver.handle(pending, true)
              expect(chat.friends.some((f) => f.friend_uid === sender.session.uid)).toBe(true)
            }
            if (policy !== 2) {
              await activate(sender)
              expect(chat.friends.some((f) => f.friend_uid === target.session.uid)).toBe(true)
              const current = await contacts()
              current.friendAction(
                chat.friends.find((f) => f.friend_uid === target.session.uid)!,
                false,
              )
              await action()
              expect(
                (await api.call('api/friend/relation', { target_uid: target.session.uid }))
                  .is_friend,
              ).toBe(false)
            }
          }
          await activate(target)
          await (await settings()).setConfig('friend_policy', 1)
        },
      )
      await scenario(
        'search permissions: account and phone toggles apply immediately to UI and direct API',
        async () => {
          const searcher = users[6]!,
            target = users[7]!
          for (const [key, mode, query, identity] of [
            ['allow_account_id_search', 'account', target.account, { account_id: target.account }],
            [
              'allow_phone_search',
              'phone',
              target.phone,
              { country_code: '+86', phone: target.phone },
            ],
          ] as const) {
            for (const enabled of [true, false, true]) {
              await activate(target)
              const preferences = await settings()
              await preferences.setConfig(key, enabled)
              expect(preferences.config[key]).toBe(enabled)
              await activate(searcher)
              const cp = await contacts()
              cp.searchMode = mode
              cp.search = query
              await cp.find()
              if (enabled) {
                expect(cp.result?.uid).toBe(target.session.uid)
                expect((await api.call('api/user/search', identity)).uid).toBe(target.session.uid)
              } else {
                expect(cp.result).toBeNull()
                await expect(api.call('api/user/search', identity)).rejects.toMatchObject({
                  code: 1404,
                })
              }
            }
          }
        },
      )
      await scenario(
        'group permissions: search switch, three join policies and member invitation policy',
        async () => {
          const member = users[6]!,
            applicant = users[7]!,
            outsider = users[8]!
          await activate(a)
          let create!: () => void
          const Host = defineComponent({
            name: 'PermissionCreateHost',
            setup() {
              create = useCreateGroup(() => {}).createGroup
              return () => h('div')
            },
          })
          await mount(Host, 'PermissionCreateHost')
          create()
          const name = 'Permission QA ' + accountPrefix
          await action({ conv_name: name })
          const id = chat.selected!.conversation.conv_id
          groups.set(id, a)
          for (const enabled of [true, false, true]) {
            await activate(a)
            const owner = await group(id)
            await owner.updateConfig('search_enabled', enabled)
            expect(owner.config.search_enabled).toBe(enabled ? 1 : 0)
            await activate(outsider)
            const cp = await contacts()
            cp.searchMode = 'group'
            cp.search = name
            await cp.find()
            expect((cp.result.items || []).some((g: any) => g.conv_id === id)).toBe(enabled)
            expect(
              (await api.call('api/group/search', { keyword: name })).items?.some(
                (g) => g.conv_id === id,
              ) || false,
            ).toBe(enabled)
          }
          await activate(a)
          await (await group(id)).updateConfig('join_policy', 0)
          await activate(member)
          let cp = await contacts()
          cp.request(id, true)
          await action()
          expect((await api.call('api/group/self_detail', { conv_id: id })).member_status).toBe(0)
          await activate(a)
          await (await group(id)).updateConfig('join_policy', 1)
          await activate(applicant)
          cp = await contacts()
          cp.request(id, true)
          await action()
          await expect(api.call('api/group/self_detail', { conv_id: id })).rejects.toMatchObject({
            code: 4403,
          })
          expect(chat.groups.some((g) => g.conv_id === id)).toBe(false)
          await activate(a)
          let owner = await group(id)
          owner.tab = 'requests'
          await until(() =>
            [...document.querySelectorAll('button')].some((b) => b.textContent?.trim() === '同意'),
          )
          ;[...document.querySelectorAll<HTMLButtonElement>('button')]
            .find((b) => b.textContent?.trim() === '同意')!
            .click()
          await action()
          await activate(applicant)
          expect((await api.call('api/group/self_detail', { conv_id: id })).member_status).toBe(0)
          await activate(a)
          owner = await group(id)
          await owner.updateConfig('join_policy', 2)
          await owner.updateConfig('invite_policy', 0)
          await activate(outsider)
          cp = await contacts()
          cp.request(id, true)
          await action({}, false)
          closeAction()
          await expect(api.call('api/group/send_request', { conv_id: id })).rejects.toMatchObject({
            code: 4403,
          })
          await activate(member)
          let g = await group(id)
          expect(g.canInvite).toBe(false)
          expect(document.body.textContent?.includes('邀请好友')).toBe(false)
          g.invite()
          await action({ member_uids: [outsider.session.uid] }, false)
          closeAction()
          await activate(a)
          await (await group(id)).updateConfig('invite_policy', 1)
          await activate(member)
          g = await group(id)
          expect(g.canInvite).toBe(true)
          g.invite()
          await action({ member_uids: [outsider.session.uid] })
          await activate(a)
          await until(
            async () =>
              (await api.call('api/group/member_task_status', { conv_id: id })).pending_count === 0,
          )
          expect((await api.call('api/group/detail', { conv_id: id })).member_count).toBe(4)
          await activate(outsider)
          expect((await api.call('api/group/self_detail', { conv_id: id })).member_status).toBe(0)
          await activate(a)
          owner = await group(id)
          owner.leave(true)
          await action()
          groups.delete(id)
        },
      )
      await scenario(
        'ten users: all 45 friend pairs and ten blacklist/unblock cycles',
        async () => {
          for (let i = 0; i < users.length; i++) {
            for (let j = i + 1; j < users.length; j++) {
              await requestFriend(users[i]!, users[j]!, true)
            }
          }
          for (const [index, user] of users.entries()) {
            await activate(user)
            expect(new Set(chat.friends.map((f) => f.friend_uid)).size).toBe(9)
            const peer = users[(index + 1) % users.length]!
            const cp = await contacts()
            cp.friendAction(
              chat.friends.find((f) => f.friend_uid === peer.session.uid)!,
              true,
            )
            await action()
            expect(
              (await api.call('api/friend/relation', { target_uid: peer.session.uid })).blocked,
            ).toBe(true)
            const vm = await settings()
            vm.unblock(peer.session.uid)
            await action()
            expect(
              (await api.call('api/friend/relation', { target_uid: peer.session.uid })).blocked,
            ).toBe(false)
            const list = await contacts()
            await list.openFriend(chat.friends.find((f) => f.friend_uid === peer.session.uid)!)
            await chat.send('ten-person private ' + index)
            await vi.waitFor(() => expect(chat.pending.at(-1)?.state).toBe('accepted'))
          }
          // Every recipient sees the preceding user's actual persisted private message.
          for (const [index, user] of users.entries()) {
            await activate(user)
            const from = users[(index + users.length - 1) % users.length]!
            const cp = await contacts()
            await cp.openFriend(chat.friends.find((f) => f.friend_uid === from.session.uid)!)
            await until(async () => {
              await chat.loadHistory(true)
              return chat.messages.some((m) =>
                m.body.includes('ten-person private ' + ((index + 9) % 10)),
              )
            })
          }
        },
      )
      await scenario(
        'ten users: async group membership, nicknames, messaging and role isolation',
        async () => {
          await activate(a)
          let create!: () => void
          const Host = defineComponent({
            name: 'TenPersonCreateHost',
            setup() {
              create = useCreateGroup(() => {}).createGroup
              return () => h('div')
            },
          })
          await mount(Host, 'TenPersonCreateHost')
          create()
          await action({
            conv_name: 'Ten-person QA ' + accountPrefix,
            member_uids: users.slice(1).map((u) => u.session.uid),
          })
          const id = chat.selected!.conversation.conv_id
          groups.set(id, a)
          await until(async () => {
            const status = await api.call('api/group/member_task_status', { conv_id: id })
            return status.pending_count === 0 && status.failed_count === 0
          })
          for (const [index, user] of users.entries()) {
            await activate(user)
            const g = await group(id)
            expect(g.group.member_count).toBe(10)
            g.nickname()
            await action({ nickname: 'ten-role-' + index })
            expect(g.self.alias).toBe('ten-role-' + index)
            await chat.openConversation(id, 2, 'ten people')
            await chat.send('ten-person group ' + index)
            await vi.waitFor(() => expect(chat.pending.at(-1)?.state).toBe('accepted'))
          }
          await activate(a)
          let owner = await group(id)
          for (const [user, rights] of [
            [b, 32],
            [c, 4],
            [d, 8],
          ] as const) {
            owner.memberAction('add_admin', { member_uid: user.session.uid })
            await action({ admin_rights: rights })
          }
          await activate(b)
          let manager = await group(id)
          expect(manager.canModerate).toBe(true)
          expect(manager.canEdit).toBe(false)
          manager.memberAction('remove_member', { member_uid: c.session.uid })
          await action({}, false)
          closeAction()
          const removed = users[9]!
          manager.memberAction('remove_member', { member_uid: removed.session.uid })
          await action()
          expect(manager.group.member_count).toBe(9)
          await activate(removed)
          const rejected = await mount(GroupPanel, 'GroupPanel', { id })
          await until(() => rejected.error)
          expect(rejected.group).toBeNull()
          await chat.openConversation(id, 2, 'removed member')
          expect(await chat.send('removed member must not send')).toBe(false)
          expect(chat.pending.some((row) => row.text === 'removed member must not send')).toBe(
            false,
          )
          await activate(c)
          const inviter = await group(id)
          expect(inviter.canApprove).toBe(true)
          expect(inviter.canModerate).toBe(false)
          inviter.invite()
          await action({ member_uids: [removed.session.uid, removed.session.uid] }, false)
          expect(actionDialog.error).toContain('unique')
          closeAction()
          inviter.invite()
          await action({ member_uids: [removed.session.uid, b.session.uid] })
          await activate(a)
          await until(
            async () =>
              (await api.call('api/group/member_task_status', { conv_id: id })).pending_count === 0,
          )
          owner = await group(id)
          expect(owner.group.member_count).toBe(10)
          expect(
            new Set(
              (await loadPage('api/group/member_list', { conv_id: id }, '0')).items.map(
                (m) => m.member_uid,
              ),
            ).size,
          ).toBe(10)
          owner.memberAction('mute_member', { member_uid: b.session.uid })
          await action({ minutes: 0 })
          await activate(b)
          await chat.openConversation(id, 2, 'muted administrator')
          await chat.send('personally muted administrator must not send')
          await vi.waitFor(() => expect(chat.pending.at(-1)?.state).toBe('failed'))
          await activate(a)
          owner = await group(id)
          owner.memberAction('unmute_member', { member_uid: b.session.uid })
          await action()
          await owner.muteAll(true)
          await activate(removed)
          await chat.openConversation(id, 2, 'global mute member')
          await chat.send('global mute must deny regular member')
          await vi.waitFor(() => expect(chat.pending.at(-1)?.state).toBe('failed'))
          await activate(b)
          await chat.openConversation(id, 2, 'global mute administrator')
          await chat.send('administrator may send under global mute')
          await vi.waitFor(() => expect(chat.pending.at(-1)?.state).toBe('accepted'))
          await activate(a)
          owner = await group(id)
          await owner.muteAll(false)
          const nextOwner = users[4]!
          owner.memberAction('transfer_ownership', { member_uid: nextOwner.session.uid })
          await action()
          groups.set(id, nextOwner)
          expect(owner.owner).toBe(false)
          await activate(nextOwner)
          owner = await group(id)
          expect(owner.owner).toBe(true)
          owner.memberAction('remove_admin', { member_uid: b.session.uid })
          await action()
          await activate(b)
          manager = await group(id)
          expect(manager.canModerate).toBe(false)
          manager.memberAction('remove_member', { member_uid: users[8]!.session.uid })
          await action({}, false)
          closeAction()
          await activate(nextOwner)
          owner = await group(id)
          owner.leave(true)
          await action()
          groups.delete(id)
        },
      )
      await scenario(
        'token refresh, login/logout, device removal, password change/reset and account deletion',
        async () => {
          await activate(a)
          // Dispose groups before revoking/deleting their only owner's credentials.
          phase = 'cleanup'
          for (const [id, owner] of groups) {
            expect(owner).toBe(a)
            await originalCall('api/group/dissolve', { conv_id: id })
            groups.delete(id)
          }
          phase = 'component'
          const beforeRefresh = () =>
            calls.filter((c) => c.endpoint === 'open/user/refresh_token').length
          const initial = api.sessions.read()!
          api.sessions.write({ ...initial, access_expires_ts: 0 })
          let before = beforeRefresh()
          await Promise.all(Array.from({ length: 50 }, () => api.call('api/user/config')))
          expect(beforeRefresh() - before).toBe(1)
          expect(api.sessions.read()!.refresh_token).not.toBe(initial.refresh_token)
          const fresh = api.sessions.read()!
          api.sessions.write({
            ...fresh,
            access_token: 'qa-rejected-access-token',
            access_expires_ts: Date.now() + 60000,
          })
          before = beforeRefresh()
          await Promise.all(Array.from({ length: 50 }, () => api.call('api/user/config')))
          expect(beforeRefresh() - before).toBe(1)
          a.session = api.sessions.read()!
          const extra = await originalCall('open/user/sign_in', {
            country_code: '+86',
            phone: a.phone,
            password: (await import('../src/models/password')).passwordDigest(a.password),
            device_id: crypto.randomUUID(),
            platform: 4,
          })
          let vm = await settings()
          await vm.load()
          const device = vm.devices.find((d: any) => d.session_id === extra.session_id)
          expect(device).toBeTruthy()
          vm.remove(device)
          await action()
          expect(vm.devices.some((d: any) => d.session_id === extra.session_id)).toBe(false)
          vm.password()
          await action({ old_password: a.password, password: 'QA-new-123456' }, null)
          a.password = 'QA-new-123456'
          expect(chat.authenticated).toBe(false)
          let auth = await mount(AuthView, 'AuthView')
          auth.form.account_id = a.account
          auth.form.password = a.password
          await auth.submit()
          expect(auth.error).toBe('')
          a.session = api.sessions.read()!
          vm = await settings()
          vm.logout()
          await action({}, null)
          expect(chat.authenticated).toBe(false)
          auth = await mount(AuthView, 'AuthView')
          auth.mode = 'reset_password'
          auth.form.country_code = '+86'
          auth.form.phone = a.phone
          auth.form.password = 'QA-reset-123456'
          auth.form.code = code
          await auth.sendCode()
          await auth.submit()
          expect(auth.error).toBe('')
          a.password = 'QA-reset-123456'
          auth.form.account_id = a.account
          auth.form.password = a.password
          await auth.submit()
          expect(auth.error).toBe('')
          a.session = api.sessions.read()!
          vm = await settings()
          vm.deleteAccount()
          await action({ password: a.password }, null)
          expect(chat.authenticated).toBe(false)
          users.splice(users.indexOf(a), 1)
          active = undefined
        },
      )
      const expected: string[] = []
      const routeMethods = new Map<string, string>()
      const routerDir = '../apps/interfaces/internal/router'
      const open = new Set([
        'app_config',
        'sign_up',
        'sign_in',
        'send_code',
        'reset_password',
        'refresh_token',
      ])
      for (const file of await readdir(routerDir)) {
        const module = /^router_(user|friend|group|conversation|msg|history|oss)\.go$/.exec(
          file,
        )?.[1]
        if (!module) continue
        const source = await readFile(`${routerDir}/${file}`, 'utf8')
        for (const match of source.matchAll(/\.(GET|POST)\("([^"\n]+)"/g)) {
          const prefix = module === 'user' && open.has(match[2]!) ? 'open' : 'api'
          const endpoint = `${prefix}/${module}/${match[2]}`
          expected.push(endpoint)
          routeMethods.set(endpoint, match[1]!)
        }
      }
      const covered = new Set(
        calls.filter((c) => c.phase === 'component' && c.success).map((c) => c.endpoint),
      )
      expect(
        expected.filter((e) => !covered.has(e)),
        'uncovered real component workflows',
      ).toEqual([])
      expect([...expected].sort(), 'registered routes and generated API contracts').toEqual(
        Object.keys(methods).sort(),
      )
      for (const endpoint of expected)
        expect(routeMethods.get(endpoint), endpoint).toBe(methods[endpoint as keyof typeof methods])
      await scenario(
        'public configuration is accessible, other routes reject missing credentials or input',
        async () => {
          for (const endpoint of expected) {
            const method = routeMethods.get(endpoint)!
            const response = await fetch(new URL(endpoint, base.origin + '/'), {
              method,
              headers: { 'Content-Type': 'application/json' },
              body: method === 'POST' ? '{}' : undefined,
            })
            const rejected = await response.json()
            expect(rejected.code, endpoint).toBe(
              endpoint === 'open/user/app_config' ? 0 : endpoint.startsWith('api/') ? 401 : 1702,
            )
          }
        },
      )
    } finally {
      unmount()
      phase = 'cleanup'
      const cleanupErrors: string[] = []
      for (const [id, owner] of groups) {
        api.sessions.write(owner.session)
        await originalCall('api/group/dissolve', { conv_id: id }).catch((e) =>
          cleanupErrors.push(e.message),
        )
      }
      for (const user of users) {
        try {
          const session = await originalCall('open/user/sign_in', {
            country_code: '+86',
            phone: user.phone,
            password: (await import('../src/models/password')).passwordDigest(user.password),
            device_id: crypto.randomUUID(),
            platform: 5,
          })
          api.sessions.write(session)
          await originalCall('api/user/delete', {
            password: (await import('../src/models/password')).passwordDigest(user.password),
          })
        } catch (error) {
          cleanupErrors.push((error as Error).message)
        }
      }
      chat.reset()
      api.sessions.clear()
      vi.restoreAllMocks()
      vi.unstubAllGlobals()
      const dir = '../.tmp/api-scenarios'
      await mkdir(dir, { recursive: true })
      await writeFile(
        dir + '/results.json',
        JSON.stringify({ results, calls, cleanupErrors }, null, 2),
      )
      expect(cleanupErrors, 'fixture cleanup').toEqual([])
    }
  },
  180000,
)
