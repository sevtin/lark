import { onScopeDispose, watch, type WatchSource } from 'vue'
import { closeAction, openAction, type Action } from './actions'

/** Binds delayed actions to their original entity and component lifetime. */
export function useActionScope(source: WatchSource<unknown>) {
  let generation = 0
  let active = true
  let dialog: number | undefined
  function retire() {
    generation++
    if (dialog !== undefined) closeAction(dialog)
    dialog = undefined
  }
  watch(source, retire, { flush: 'sync' })
  onScopeDispose(() => {
    active = false
    retire()
  })
  function captureScope(): () => boolean {
    const current = generation
    return () => active && current === generation
  }
  return {
    captureScope,
    openAction(action: Action) {
      if (!active) return
      const isCurrent = captureScope()
      dialog = openAction({
        ...action,
        submit: async (values) => {
          if (!isCurrent()) throw new Error('操作对象已变化，请重新打开操作窗口')
          await action.submit(values)
        },
      })
    },
  }
}
