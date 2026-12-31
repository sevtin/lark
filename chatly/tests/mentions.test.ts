import { expect, it } from 'vitest'
import { composeMentionMessage, mentionQuery, selectDraftMention } from '../src/models/mentions'

it('finds only the @ token beside the caret', () => {
  expect(mentionQuery('你好 @小林', 6)).toEqual({ start: 3, end: 6, query: '小林' })
  expect(mentionQuery('mail@example.com', 16)).toBeNull()
  expect(mentionQuery('@小林 你好', 6)).toBeNull()
})

it('keeps one chip per member and lets @all replace individual members', () => {
  const lin = { uid: '43', display_name: '小林' }
  const all = { uid: '0', display_name: '所有人' }
  expect(selectDraftMention([lin], lin)).toEqual([lin])
  expect(selectDraftMention([lin], all)).toEqual([all])
  expect(selectDraftMention([all], lin)).toEqual([lin])
})

it('generates UTF-16 ranges when sending selected chips', () => {
  const result = composeMentionMessage('开会', [
    { uid: '9007199254740993', display_name: '研发🍀' },
    { uid: '44', display_name: '小林' },
  ])
  expect(result).toEqual({
    text: '@研发🍀 @小林 开会',
    mentions: [
      { uid: '9007199254740993', display_name: '研发🍀', offset: 0, length: 5 },
      { uid: '44', display_name: '小林', offset: 6, length: 3 },
    ],
  })
  expect(composeMentionMessage('', [{ uid: '0', display_name: '所有人' }]).text).toBe('@所有人')
})
