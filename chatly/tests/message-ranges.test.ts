import { expect, it } from 'vitest'
import {
  confirmedHistoryRanges,
  historyReadRange,
  mergeRanges,
  subtractRange,
} from '../src/models/message-ranges'

it.each([
  {
    name: 'fully confirmed history',
    lower: '0',
    head: '10',
    holes: [],
    before: undefined,
    expected: {
      range: { lower: '1', upper: '10' },
      nextSeq: '1',
      hasMore: false,
      gap: false,
      confirmed: true,
    },
  },
  {
    name: 'known latest fragment after a middle hole',
    lower: '0',
    head: '10',
    holes: [{ lower: '3', upper: '5' }],
    before: undefined,
    expected: {
      range: { lower: '6', upper: '10' },
      nextSeq: '6',
      hasMore: true,
      gap: true,
      confirmed: true,
    },
  },
  {
    name: 'unknown tail with a known older fragment',
    lower: '0',
    head: '10',
    holes: [{ lower: '9', upper: '10' }],
    before: undefined,
    expected: {
      range: { lower: '1', upper: '8' },
      nextSeq: '1',
      hasMore: false,
      gap: true,
      confirmed: true,
    },
  },
  {
    name: 'older anchor blocked by a hole',
    lower: '0',
    head: '10',
    holes: [{ lower: '3', upper: '5' }],
    before: '6',
    expected: { range: null, nextSeq: '6', hasMore: true, gap: true, confirmed: false },
  },
  {
    name: 'entire history unknown',
    lower: '0',
    head: '10',
    holes: [{ lower: '1', upper: '10' }],
    before: undefined,
    expected: { range: null, nextSeq: '1', hasMore: false, gap: true, confirmed: false },
  },
  {
    name: 'confirmed empty history',
    lower: '0',
    head: '0',
    holes: [],
    before: undefined,
    expected: { range: null, nextSeq: '1', hasMore: false, gap: false, confirmed: true },
  },
  {
    name: 'cleared history boundary',
    lower: '10',
    head: '10',
    holes: [],
    before: undefined,
    expected: { range: null, nextSeq: '11', hasMore: false, gap: false, confirmed: true },
  },
])('selects the physical read range for $name', ({ lower, head, holes, before, expected }) => {
  expect(historyReadRange(lower, head, holes, before)).toEqual(expected)
})

it('preserves decimal precision and does not change persisted holes while selecting a fragment', () => {
  const head = '9223372036854775807'
  const holes = [{ lower: '1', upper: '9007199254740993' }]
  expect(historyReadRange('0', head, holes)).toMatchObject({
    range: { lower: '9007199254740994', upper: head },
    confirmed: true,
    hasMore: true,
  })
  expect(holes).toEqual([{ lower: '1', upper: '9007199254740993' }])
})

it('matches interval arithmetic against enumerated sparse ranges', () => {
  for (let start = 1; start < 12; start++)
    for (let end = start; end < 15; end++) {
      const ranges = mergeRanges([
        { lower: '1', upper: '4' },
        { lower: '8', upper: '14' },
        { lower: '3', upper: '6' },
      ])
      const result = subtractRange(ranges, { lower: String(start), upper: String(end) })
      for (let value = 1; value <= 16; value++)
        expect(result.some((r) => BigInt(r.lower) <= value && BigInt(r.upper) >= value)).toBe(
          (value <= 6 || (value >= 8 && value <= 14)) && !(value >= start && value <= end),
        )
    }
})

it('derives confirmed fragments as the exact complement of holes inside history bounds', () => {
  for (let lower = 0; lower < 5; lower++)
    for (let head = lower; head < 12; head++) {
      const holes = mergeRanges([
        { lower: '2', upper: '4' },
        { lower: '7', upper: '9' },
      ])
      const fragments = confirmedHistoryRanges(String(lower), String(head), holes)
      for (let seq = 0; seq <= 12; seq++)
        expect(
          fragments.some((range) => BigInt(range.lower) <= seq && BigInt(range.upper) >= seq),
        ).toBe(
          seq > lower &&
            seq <= head &&
            !holes.some((range) => BigInt(range.lower) <= seq && BigInt(range.upper) >= seq),
        )
    }
})

it('keeps fragment bounds precise and clips explicit anchors to the committed head', () => {
  const head = '9007199254741000'
  expect(
    confirmedHistoryRanges('9007199254740992', head, [
      { lower: '9007199254740995', upper: '9007199254740997' },
    ]),
  ).toEqual([
    { lower: '9007199254740993', upper: '9007199254740994' },
    { lower: '9007199254740998', upper: head },
  ])
  expect(historyReadRange('0', '10', [], '20').range).toEqual({ lower: '1', upper: '10' })
})
