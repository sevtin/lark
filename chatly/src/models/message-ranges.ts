export interface SequenceRange {
  lower: string
  upper: string
}
export interface HistoryReadRange {
  range: SequenceRange | null
  nextSeq: string
  hasMore: boolean
  gap: boolean
  confirmed: boolean
}
const n = (value: string) => BigInt(value)

/** Complement of sorted, disjoint persisted holes within current history bounds. */
export function confirmedHistoryRanges(
  lower: string,
  head: string,
  holes: readonly SequenceRange[],
): SequenceRange[] {
  const upper = n(head)
  let next = n(lower) + 1n
  const result: SequenceRange[] = []
  for (const hole of holes) {
    if (n(hole.upper) < next) continue
    if (n(hole.lower) > upper) break
    if (n(hole.lower) > next)
      result.push({ lower: String(next), upper: String(n(hole.lower) - 1n) })
    next = n(hole.upper) + 1n
    if (next > upper) return result
  }
  if (next <= upper) result.push({ lower: String(next), upper: head })
  return result
}

/** Inclusive ranges overlap at their shared endpoint as well. */
export function rangesIntersect(left: SequenceRange, right: SequenceRange): boolean {
  return n(left.lower) <= n(right.upper) && n(left.upper) >= n(right.lower)
}

/** Selects one confirmed fragment without joining records across an unknown range. */
export function historyReadRange(
  lower: string,
  head: string,
  holes: readonly SequenceRange[],
  before?: string,
): HistoryReadRange {
  const historyStart = n(lower) + 1n
  const ceiling = before && n(before) <= n(head) ? n(before) : n(head) + 1n
  const fragments = confirmedHistoryRanges(lower, head, holes)
  const fragment = before
    ? fragments.find((range) => n(range.lower) < ceiling && n(range.upper) >= ceiling - 1n)
    : fragments.at(-1)
  if (before && ceiling > historyStart && !fragment)
    return { range: null, nextSeq: before, hasMore: true, gap: true, confirmed: false }
  const range = fragment
    ? {
        lower: fragment.lower,
        upper: String(ceiling - 1n < n(fragment.upper) ? ceiling - 1n : n(fragment.upper)),
      }
    : null
  const olderGap = !!range && n(range.lower) > historyStart
  const tailGap = !before && (range ? n(range.upper) < n(head) : historyStart <= n(head))
  return {
    range,
    nextSeq: range?.lower || String(historyStart),
    hasMore: olderGap,
    gap: olderGap || tailGap,
    confirmed: range !== null || (!olderGap && !tailGap),
  }
}
export function mergeRanges(ranges: SequenceRange[]): SequenceRange[] {
  const sorted = ranges
    .filter((r) => n(r.lower) <= n(r.upper))
    .map((r) => ({ ...r }))
    .sort((a, b) => (n(a.lower) < n(b.lower) ? -1 : 1))
  const result: SequenceRange[] = []
  for (const range of sorted) {
    const last = result.at(-1)
    if (last && n(range.lower) <= n(last.upper) + 1n) {
      if (n(range.upper) > n(last.upper)) last.upper = range.upper
    } else result.push(range)
  }
  return result
}
export function subtractRange(ranges: SequenceRange[], covered: SequenceRange): SequenceRange[] {
  return ranges.flatMap((range) => {
    if (n(range.upper) < n(covered.lower) || n(range.lower) > n(covered.upper)) return [range]
    const pieces: SequenceRange[] = []
    if (n(range.lower) < n(covered.lower))
      pieces.push({ lower: range.lower, upper: String(n(covered.lower) - 1n) })
    if (n(range.upper) > n(covered.upper))
      pieces.push({ lower: String(n(covered.upper) + 1n), upper: range.upper })
    return pieces
  })
}
