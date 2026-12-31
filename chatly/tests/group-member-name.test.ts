import { expect, it } from 'vitest'
import { groupMemberName } from '../src/models/group-members'

it('uses the group alias first, then the server nickname, then the UID', () => {
  const member = { member_uid: '9007199254740993', alias: '群内别名', nickname: '公开昵称' }
  expect(groupMemberName(member)).toBe('群内别名')
  expect(groupMemberName({ ...member, alias: '' })).toBe('公开昵称')
  expect(groupMemberName({ ...member, alias: '', nickname: '' })).toBe('9007199254740993')
})
