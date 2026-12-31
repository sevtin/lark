package xjwt

import "strconv"

// SessionState is the Redis authorization projection, written by domain/cache
// and consumed by API middleware. It contains no credentials or refresh token.
type SessionState struct {
	Version   uint64 `json:"version"`
	ExpiresTs int64  `json:"expires_ts"`
	Platform  uint32 `json:"platform"`
}

func SessionStateKey(uid int64) string {
	return "user:auth:{" + strconv.FormatInt(uid, 10) + "}"
}
