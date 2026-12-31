import { createHash } from 'node:crypto'
import { describe, expect, it } from 'vitest'
import { passwordDigest } from '../src/models/password'
describe('password MD5 wire format', () => {
  it('uses a single lowercase hexadecimal MD5 of the original UTF-8 bytes', () => {
    for (const value of [
      'Password-123',
      '密码测试123',
      ' with spaces ',
      '0123456789abcdef0123456789abcdef',
    ]) {
      const digest = passwordDigest(value)
      expect(digest).toBe(createHash('md5').update(value, 'utf8').digest('hex'))
      expect(digest).toMatch(/^[0-9a-f]{32}$/)
    }
  })
  it('validates original byte length before hashing and does not trim passwords', () => {
    expect(() => passwordDigest('short')).toThrow('8～72')
    expect(() => passwordDigest('a'.repeat(73))).toThrow('8～72')
    expect(() => passwordDigest('密'.repeat(25))).toThrow('8～72')
    expect(passwordDigest('a'.repeat(72))).toHaveLength(32)
    expect(passwordDigest(' password ')).not.toBe(passwordDigest('password'))
  })
})
