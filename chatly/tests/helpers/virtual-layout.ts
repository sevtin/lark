// happy-dom has no layout engine; simulate observer sizes for virtual viewport tests.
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
