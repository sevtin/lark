// @vitest-environment happy-dom
import { afterEach, expect, it } from 'vitest'
import { ApiError } from '../src/api/client'
import { isFundingRejection } from '../src/api/funding'
import {
  cnyToCents,
  isPayPassword,
  maximumFundingAmountCents,
  readFundingRequest,
} from '../src/models/funding'

afterEach(() => sessionStorage.clear())

it.each(['123456', '000000', '999999'])('accepts six ASCII digits: %s', (value) => {
  expect(isPayPassword(value)).toBe(true)
})
it.each(['12345', '1234567', '１２３４５６', '12345a', ' 123456', '123456\n'])(
  'rejects an invalid payment password: %s',
  (value) => expect(isPayPassword(value)).toBe(false),
)
it('distinguishes current business rejections from unknown execution results', () => {
  for (let code = 6001; code <= 6013; code++) {
    expect(isFundingRejection(new ApiError(code, 'rejected'))).toBe(true)
  }
  for (const error of [
    new ApiError(6000, 'unknown'),
    new ApiError(6014, 'unknown'),
    new ApiError(500, 'execution failed'),
    new Error('network failed'),
    { code: 6003 },
    null,
  ]) {
    expect(isFundingRejection(error)).toBe(false)
  }
})
it('checks the amount ceiling without losing integer precision', () => {
  expect(cnyToCents('92233720368547758.07')).toBe(String(maximumFundingAmountCents))
  expect(() => cnyToCents('92233720368547758.08')).toThrow('金额超出允许范围')
})
it.each([200, 201])('checks the persisted envelope share bound: %s', (count) => {
  const item = {
    uid: '10',
    requestId: 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa',
    mode: 'envelope',
    amount: '1000',
    remark: '',
    convId: '20',
    convType: 2,
    envelopeType: 1,
    totalCount: count,
  }
  sessionStorage.setItem('chatly.funding.request:10', JSON.stringify(item))
  expect(readFundingRequest('10')).toEqual(count === 200 ? item : null)
})
