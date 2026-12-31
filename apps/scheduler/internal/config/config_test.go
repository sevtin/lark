package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	cfg, err := Load("../../../../configs/scheduler.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mysql.Address == "" || cfg.Mysql.Db == "" {
		t.Fatal("unexpected config fields")
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("mysql:\n  password: [private-secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || strings.Contains(err.Error(), "private-secret") {
		t.Fatalf("invalid YAML error: %v", err)
	}
	if _, err := Load(filepath.Join(t.TempDir(), "missing.yaml")); err == nil {
		t.Fatal("missing config accepted")
	}
}
