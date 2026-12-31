import { reactive } from 'vue'
export interface Field {
  key: string
  label: string
  type?:
    | 'text'
    | 'password'
    | 'textarea'
    | 'number'
    | 'switch'
    | 'select'
    | 'members'
    | 'group_members'
    | 'contact_card'
    | 'avatar'
  convId?: string
  options?: { label: string; value: string | number }[]
  required?: boolean
  disabled?: boolean
  max?: number
  placeholder?: string
  selectAll?: boolean
}
export interface Action {
  title: string
  description?: string
  fields: Field[]
  initial?: Record<string, any>
  danger?: boolean
  submitLabel?: string
  submit: (values: Record<string, any>) => Promise<void>
}
export const actionDialog = reactive<{
  show: boolean
  action: Action | null
  values: Record<string, any>
  busy: boolean
  error: string
}>({ show: false, action: null, values: {}, busy: false, error: '' })
let revision = 0

/** Prevents delayed reads from replacing a dialog opened or dismissed since they began. */
export function captureActionRevision(): () => boolean {
  const current = revision
  return () => current === revision
}

export function closeAction(id?: number) {
  if (id !== undefined && id !== revision) return
  revision++
  actionDialog.show = false
  actionDialog.action = null
  actionDialog.values = {}
  actionDialog.busy = false
  actionDialog.error = ''
}

export function openAction(action: Action): number {
  closeAction()
  actionDialog.action = action
  actionDialog.values = { ...action.initial }
  actionDialog.show = true
  return revision
}

/** A completed submission may update only the dialog that started it. */
export async function submitAction(): Promise<boolean> {
  if (!actionDialog.action || actionDialog.busy || !actionDialog.show) return false
  const current = revision
  const action = actionDialog.action
  const values = { ...actionDialog.values }
  actionDialog.busy = true
  actionDialog.error = ''
  try {
    for (const field of action.fields) {
      const value = values[field.key]
      if (
        (field.type === 'members' || field.type === 'group_members') &&
        field.max &&
        Array.isArray(value) &&
        value.length > field.max
      )
        throw new Error(`最多选择${field.max}位${field.type === 'members' ? '好友' : '群成员'}`)
      if (field.required && (value === undefined || value === null || String(value).trim() === ''))
        throw new Error(`请填写${field.label}`)
      if (field.type === 'number' && value !== undefined && value !== null) {
        if (typeof value !== 'number' || !Number.isSafeInteger(value) || value < 0)
          throw new Error(`${field.label}应为非负安全整数`)
        if (field.max !== undefined && value > field.max)
          throw new Error(`${field.label}不能超过${field.max}`)
      }
    }
    await action.submit(values)
    if (current !== revision) return false
    closeAction(current)
    return true
  } catch (error) {
    if (current === revision) actionDialog.error = (error as Error).message
    return false
  } finally {
    if (current === revision) actionDialog.busy = false
  }
}
export const field = (
  key: string,
  label: string,
  type: Field['type'] = 'text',
  required = false,
): Field => ({ key, label, type, required })
