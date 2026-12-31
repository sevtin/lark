/** Match the gateway's countrycode/phone/accountid validators before sending credentials. */
export function phoneIdentity(countryCode: string, value: string) {
  const country_code = countryCode.trim()
  const phone = value.trim()
  if (!/^\+[1-9]\d{0,2}$/.test(country_code) || !/^[1-9]\d{3,31}$/.test(phone)) {
    throw new Error('请填写有效的国家码与手机号')
  }
  return { country_code, phone }
}

export function loginIdentity(value: string, countryCode: string) {
  const identity = value.trim()
  if (!identity) throw new Error('请输入账号或手机号')
  if (/^\d+$/.test(identity)) return phoneIdentity(countryCode, identity)
  if (!/^[a-zA-Z][a-zA-Z0-9_]{4,31}$/.test(identity)) {
    throw new Error('账号须以字母开头，长度为 5～32 位，仅支持字母、数字和下划线')
  }
  return { account_id: identity }
}
