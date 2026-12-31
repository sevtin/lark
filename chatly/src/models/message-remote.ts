import type { ApiClient } from '../api/client'

// The business services depend only on the typed request contract, not sessions,
// refresh timers, browser storage or the transport's concrete implementation.
export interface MessageRemote {
  call: ApiClient['call']
}
