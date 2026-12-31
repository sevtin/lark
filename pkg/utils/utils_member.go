package utils

func MemberPairHash(uid1 int64, uid2 int64) string {
	var (
		sessionKey string
	)
	if uid1 > uid2 {
		sessionKey = Int64ToString(uid1) + "-" + Int64ToString(uid2)
	} else {
		sessionKey = Int64ToString(uid2) + "-" + Int64ToString(uid1)
	}
	return MD5(sessionKey)
}
