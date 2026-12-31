package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/bytedance/sonic"

	"lark/apps/user/internal/config"
	"lark/domain/cache"
)

type CodeSender interface {
	Send(context.Context, string, string, string, string) error
}

type codeSender struct {
	cfg    config.Code
	client *http.Client
}

func NewCodeSender(cfg *config.Config) (CodeSender, error) {
	switch cfg.Code.Mode {
	case "development":
		if len(cfg.Code.DevelopmentCode) != 6 {
			return nil, errors.New("development_code must contain six digits")
		}
		for _, c := range cfg.Code.DevelopmentCode {
			if c < '0' || c > '9' {
				return nil, errors.New("development_code must contain six digits")
			}
		}
	case "webhook":
		endpoint, err := url.Parse(cfg.Code.Endpoint)
		if err != nil || endpoint.Host == "" || endpoint.Scheme != "https" || cfg.Code.Secret == "" {
			return nil, errors.New("verification webhook requires an HTTPS endpoint and secret")
		}
	default:
		return nil, errors.New("code.mode must be webhook or development")
	}
	return &codeSender{
		cfg: cfg.Code,
		client: &http.Client{
			Timeout:       5 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func (s *codeSender) Send(ctx context.Context, country, phone, purpose, code string) error {
	if s.cfg.Mode == "development" {
		return nil
	}
	payload, err := sonic.Marshal(map[string]any{
		"country_code": country, "phone": phone, "purpose": purpose, "code": code, "expires_in": cache.UserCodeTTL / time.Second,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.Endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.cfg.Secret)
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("verification delivery failed with status %d", resp.StatusCode)
	}
	return nil
}
