import { vi } from 'vitest'
import { ApiClient } from '../../src/api/client'
import { loadAppConfig } from '../../src/api/app-config'

/** Supply the same resource prefix that a real app launch obtains before mounting. */
export async function configureResources(resource_url = 'https://example.test') {
  const client = new ApiClient('https://entry.test')
  const call = vi
    .spyOn(client, 'call')
    .mockResolvedValue({ resource_url, api_url: 'https://api.test' } as never)
  await loadAppConfig(client)
  call.mockRestore()
}
