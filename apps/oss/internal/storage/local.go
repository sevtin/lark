package storage

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"lark/apps/oss/internal/config"
	"lark/pkg/utils"
)

var resourcePattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}(\.[a-z0-9]{1,10})?$`)
var extensionPattern = regexp.MustCompile(`^\.[a-z0-9]{1,10}$`)

type Local struct {
	dir     string
	baseURL string
}

func NewLocal(cfg *config.Config) (*Local, error) {
	u, err := url.Parse(cfg.PublicBaseURL)
	if err != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return nil, fmt.Errorf("oss public_base_url must be an absolute HTTP URL without credentials, query or fragment")
	}
	if cfg.StorageDir == "" {
		return nil, fmt.Errorf("oss storage_dir is required")
	}
	dir, err := filepath.Abs(cfg.StorageDir)
	if err != nil {
		return nil, fmt.Errorf("resolve oss storage directory: %w", err)
	}
	if err := os.MkdirAll(dir, 0750); err != nil {
		return nil, fmt.Errorf("create oss storage directory: %w", err)
	}
	return &Local{dir: dir, baseURL: strings.TrimRight(cfg.PublicBaseURL, "/")}, nil
}

func (s *Local) Save(ctx context.Context, name string, content []byte) (string, error) {
	ext := strings.ToLower(filepath.Ext(name))
	if !extensionPattern.MatchString(ext) {
		ext = ""
	}
	id := utils.NewUUID() + ext
	file, err := os.CreateTemp(s.dir, ".upload-*")
	if err != nil {
		return "", fmt.Errorf("create upload temporary file: %w", err)
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err := file.Write(content); err != nil {
		return "", fmt.Errorf("write upload: %w", err)
	}
	if err := file.Close(); err != nil {
		return "", fmt.Errorf("close upload: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// 完整写入后才发布，读取端不会看到半个文件；Link避免覆盖已有资源。
	if err := os.Link(file.Name(), filepath.Join(s.dir, id)); err != nil {
		return "", fmt.Errorf("publish upload: %w", err)
	}
	return id, nil
}
func (s *Local) Open(id string) (*os.File, error) {
	if !resourcePattern.MatchString(id) {
		return nil, os.ErrNotExist
	}
	file, err := os.OpenInRoot(s.dir, id)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, os.ErrNotExist
	}
	return file, nil
}
func (s *Local) Exists(id string) (bool, error) {
	file, err := s.Open(id)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_ = file.Close()
	return true, nil
}

func (s *Local) URL(id string) string { return s.baseURL + "/files/" + id }
