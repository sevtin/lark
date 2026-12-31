import { describe, it, expect } from 'vitest'
import { loginIdentity, phoneIdentity } from '../src/models/auth'
describe('sign-in identity', () => {
  it('routes a phone number entered in the account field to phone credentials', () => {
    expect(loginIdentity('13900000001', '+86')).toEqual({
      country_code: '+86',
      phone: '13900000001',
    })
  })
  it('trims identifiers without changing a valid account ID', () => {
    expect(loginIdentity('  Chatly_01  ', '+86')).toEqual({ account_id: 'Chatly_01' })
    expect(loginIdentity(' 13900000001 ', '+86')).toEqual({
      country_code: '+86',
      phone: '13900000001',
    })
  })
  it('preserves the selected country code for international phone sign-in', () => {
    expect(loginIdentity('9012345678', '+81')).toEqual({ country_code: '+81', phone: '9012345678' })
  })
  it('rejects missing or malformed credentials before contacting the gateway', () => {
    for (const identity of ['', 'ab', 'a-bcd', '中文账号'])
      expect(() => loginIdentity(identity, '+86')).toThrow()
    expect(() => phoneIdentity('86', '13900000001')).toThrow()
    expect(() => phoneIdentity('+86', '013900000001')).toThrow()
  })
})
