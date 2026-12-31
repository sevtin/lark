const scrollIntentIdleMs = 300

export enum HistoryScrollDirection {
  Older,
  Newer,
}

export interface HistoryScrollPosition {
  top: number
  maximum: number
}

/** Associates a native scroll stream with input, independently of layout scrolls. */
export class HistoryScrollIntent {
  private until = 0
  private dragging = false
  private version = 0

  constructor(private readonly now: () => number) {}

  get revision() {
    return this.version
  }
  get active() {
    return this.dragging || this.now() < this.until
  }
  begin() {
    this.until = this.now() + scrollIntentIdleMs
    this.version++
  }
  beginMovement(direction: HistoryScrollDirection, position: HistoryScrollPosition): boolean {
    const atBoundary =
      direction === HistoryScrollDirection.Older
        ? position.top <= 0
        : position.top >= position.maximum
    if (atBoundary) this.consume()
    else this.begin()
    return !atBoundary
  }
  beginDrag() {
    this.dragging = true
    this.begin()
  }
  endDrag() {
    if (!this.dragging) return
    this.dragging = false
    if (this.until === 0) this.consume()
    else this.begin()
  }
  observeScroll(atBottom: boolean): boolean {
    if (!this.active) return false
    // Momentum renews the idle deadline after touchmove has stopped. Once the
    // tail is reached, subsequent layout scrolling belongs to following again.
    this.until = atBottom ? 0 : this.now() + scrollIntentIdleMs
    return true
  }
  consume() {
    this.until = 0
    this.dragging = false
    this.version++
  }
}
