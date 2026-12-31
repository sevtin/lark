package conf

import (
	"testing"

	"gopkg.in/yaml.v3"
)

func TestEtcdCredentialsFromYAML(t *testing.T) {
	var cfg struct {
		Etcd Etcd `yaml:"etcd"`
	}
	if err := yaml.Unmarshal([]byte(`etcd:
  endpoints: [127.0.0.1:2379]
  username: registry-user
  password: registry-password
`), &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Etcd.Endpoints) != 1 || cfg.Etcd.Username != "registry-user" || cfg.Etcd.Password != "registry-password" {
		t.Fatal("etcd connection credentials were not parsed")
	}
}
