package ws

// ClientKey 唯一标识用户在某个平台的连接，可比较且可直接用作 map 键，无需分配内存。
type ClientKey struct {
	UserID   int64
	Platform int32
}

func newClientKey(userID int64, platform int32) ClientKey {
	return ClientKey{UserID: userID, Platform: platform}
}

func (key ClientKey) hash() uint64 {
	return uint64(key.UserID)*11400714819323198485 ^ uint64(uint32(key.Platform))*0x9e3779b9
}

func clientHash(client *Client) uint64 { return client.key.hash() }
