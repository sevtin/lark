package seqb

import (
	"bytes"
	"context"
	"errors"
	mysqldriver "github.com/go-sql-driver/mysql"
	"net"
	"sync"
	"testing"
	"time"
)

type verBlackhole struct {
	net.Conn
	intercepted chan struct{}
	once        sync.Once
}

func (c *verBlackhole) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("SELECT VERSION()")) {
		c.once.Do(func() { close(c.intercepted) })
		return len(p), nil
	}
	return c.Conn.Write(p)
}

func TestOpenVerQueryHonorsContext(t *testing.T) {
	cfg := ownedTestConfig(testConfig(t, ModeStrict))
	intercepted := make(chan struct{})
	connections := make(chan net.Conn, 4)
	const network = "seqb_ver_timeout_test"
	mysqldriver.RegisterDialContext(network, func(ctx context.Context, addr string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, err
		}
		wrapped := &verBlackhole{Conn: conn, intercepted: intercepted}
		connections <- wrapped
		return wrapped, nil
	})
	defer mysqldriver.DeregisterDialContext(network)
	parsed, err := mysqldriver.ParseDSN(cfg.MySQL.DSN)
	if err != nil {
		t.Fatal(err)
	}
	parsed.Net = network
	cfg.MySQL.DSN = parsed.FormatDSN()
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		a, err := Open(ctx, cfg)
		if a != nil {
			a.Close()
		}
		result <- err
	}()
	select {
	case <-intercepted:
	case err := <-result:
		t.Fatalf("ver query not reached: %v", err)
	case <-time.After(time.Second):
		t.Fatal("ver query not reached")
	}
	conn := <-connections
	defer conn.Close()
	select {
	case err := <-result:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("unexpected initialization error: %v", err)
		}
	case <-time.After(time.Second):
		conn.Close()
		<-result
		t.Fatal("Open ignored caller deadline")
	}
}
