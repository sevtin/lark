package conf

import (
	"testing"

	"gopkg.in/yaml.v3"
)

func TestMysqlPrimaryAndReplicaConfig(t *testing.T) {
	var parsed struct {
		Mysql Mysql `yaml:"mysql"`
	}
	err := yaml.Unmarshal([]byte(`mysql:
  address: primary:3306
  username: writer
  password: primary-secret
  db: chat
  charset: utf8mb4
  max_open_conns: 20
  replicas:
    - address: replica:3306
      username: reader
      password: replica-secret
      db: chat
`), &parsed)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Mysql.Address != "primary:3306" || parsed.Mysql.MaxOpenConns != 20 ||
		len(parsed.Mysql.Replicas) != 1 || parsed.Mysql.Replicas[0].Address != "replica:3306" ||
		parsed.Mysql.Replicas[0].Username != "reader" || parsed.Mysql.Replicas[0].Password != "replica-secret" {
		t.Fatal("MySQL topology was not parsed")
	}
}
