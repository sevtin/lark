package cache

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"lark/pkg/common/xredis"
)

// TCP连接正常且握手成功，但SUBSCRIBE永不确认；Redis普通ReadTimeout不能限制PubSub.Receive。
func TestFundingSubscriptionAcknowledgementIsBounded(t *testing.T) {
	var mu sync.Mutex
	var connections []net.Conn
	var closed bool
	subscribed := make(chan struct{})
	var subscription sync.Once
	raw := redis.NewClient(&redis.Options{
		Addr: "silent-subscription", Protocol: 2, DisableIdentity: true, ReadTimeout: 100 * time.Millisecond,
		Dialer: func(context.Context, string, string) (net.Conn, error) {
			mu.Lock()
			defer mu.Unlock()
			if closed {
				return nil, errors.New("test peer closed")
			}
			client, server := net.Pipe()
			connections = append(connections, client, server)
			go func() {
				defer server.Close()
				reader := bufio.NewReader(server)
				for {
					line, err := reader.ReadString('\n')
					if err != nil {
						return
					}
					count, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "*")))
					if err != nil {
						return
					}
					command := make([]string, count)
					for i := range command {
						line, err = reader.ReadString('\n')
						if err != nil {
							return
						}
						size, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "$")))
						if err != nil || size < 0 {
							return
						}
						value := make([]byte, size+2)
						if _, err := io.ReadFull(reader, value); err != nil {
							return
						}
						command[i] = string(value[:size])
					}
					if len(command) == 0 {
						return
					}
					if command[0] == "subscribe" {
						subscription.Do(func() { close(subscribed) })
						continue
					}
					if _, err := io.WriteString(server, "-ERR unsupported command\r\n"); err != nil {
						return
					}
				}
			}()
			return client, nil
		},
	})
	closePeer := func() {
		mu.Lock()
		defer mu.Unlock()
		closed = true
		for _, connection := range connections {
			_ = connection.Close()
		}
	}
	t.Cleanup(func() { closePeer(); _ = raw.Close() })
	c := NewFundingExpiry(xredis.WrapClient(raw, "test:"))
	done := make(chan error, 1)
	go func() { _, _, err := c.Watch(t.Context(), FundingTransfer); done <- err }()
	select {
	case <-subscribed:
	case <-time.After(time.Second):
		t.Fatal("test peer did not receive subscription")
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("silent subscription was accepted")
		}
	case <-time.After(fundingSubscribeTimeout + time.Second):
		closePeer()
		<-done
		t.Fatal("subscription acknowledgement blocked without a deadline")
	}
}
