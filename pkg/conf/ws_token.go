package conf

// WsToken is shared by the user issuer and gateway decryptor.
type WsToken struct {
	Key string `yaml:"key"`
}
