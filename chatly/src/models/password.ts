import { md5 } from '@noble/hashes/legacy.js'
import { bytesToHex } from '@noble/hashes/utils.js'

/** Hash the original UTF-8 password once; keep whitespace and case unchanged. */
export function passwordDigest(value: string): string {
  const bytes = new TextEncoder().encode(value)
  if (bytes.length < 8 || bytes.length > 72) throw new Error('密码长度应为 8～72 字节')
  return bytesToHex(md5(bytes))
}
