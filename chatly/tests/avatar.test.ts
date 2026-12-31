// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { createApp, h, nextTick, reactive } from 'vue'
import Avatar from '../src/components/Avatar.vue'
import { configureResources } from './helpers/app-config'
beforeEach(async () => {
  await configureResources('http://127.0.0.1:8083/files')
})
afterEach(() => localStorage.clear())
const cleanups: (() => void)[] = []
function mount(src = '') {
  const props = reactive({ name: 'saeipi', src })
  const container = document.createElement('div')
  document.body.append(container)
  const app = createApp({ render: () => h(Avatar, props) })
  app.mount(container)
  cleanups.push(() => {
    app.unmount()
    container.remove()
  })
  return { props, container }
}
afterEach(() => cleanups.splice(0).forEach((cleanup) => cleanup()))
describe('avatar display', () => {
  const id = '08f33035-4f61-4b28-95be-f035e891d814.jpeg'
  const url = 'http://127.0.0.1:8083/files/' + id
  it('renders the image instead of default-slot initials when a URL exists', () => {
    const { container } = mount(id)
    expect(container.querySelector('img')?.getAttribute('src')).toBe(url)
    expect(container.querySelector('img')?.getAttribute('alt')).toBe('saeipi的头像')
    expect(container.textContent).not.toContain('sa')
  })
  it('shows initials without a URL and updates when an avatar is uploaded', async () => {
    const { container, props } = mount()
    expect(container.textContent).toContain('sa')
    expect(container.querySelector('img')).toBeNull()
    props.src = id
    await nextTick()
    expect(container.querySelector('img')?.getAttribute('src')).toBe(url)
    expect(container.textContent).not.toContain('sa')
  })
  it('falls back to initials on image failure and retries a changed URL', async () => {
    const { container, props } = mount(id)
    container.querySelector('img')!.dispatchEvent(new Event('error'))
    await nextTick()
    expect(container.textContent).toContain('sa')
    expect(container.querySelector('img')).toBeNull()
    props.src = 'new.jpeg'
    await nextTick()
    await nextTick()
    expect(container.querySelector('img')?.getAttribute('src')).toBe(
      'http://127.0.0.1:8083/files/new.jpeg',
    )
  })
})
