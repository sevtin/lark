package xkfk

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IBM/sarama"
	"github.com/IBM/sarama/mocks"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

type testConsumer struct {
	sarama.ConsumerGroup
	closes atomic.Int32
}

func (c *testConsumer) Consume(ctx context.Context, _ []string, _ sarama.ConsumerGroupHandler) error {
	<-ctx.Done()
	return ctx.Err()
}
func (c *testConsumer) Close() error { c.closes.Add(1); return nil }

func TestConcurrentStartClose(t *testing.T) {
	for range 50 {
		ctx, cancel := context.WithCancel(context.Background())
		backend := &testConsumer{}
		group := &ConsumerGroup{ConsumerGroup: backend, ctx: ctx, cancel: cancel, done: make(chan struct{})}
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(group.Start)
			wg.Go(group.Close)
		}
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("Start/Close deadlocked")
		}
		group.Start()
		select {
		case <-group.Done():
		default:
			t.Fatal("Done was not closed")
		}
		if backend.closes.Load() != 1 {
			t.Fatalf("close count = %d", backend.closes.Load())
		}
	}
}

type testSession struct {
	sarama.ConsumerGroupSession
	marks, commits int
}

func (*testSession) Context() context.Context                      { return context.Background() }
func (s *testSession) MarkMessage(*sarama.ConsumerMessage, string) { s.marks++ }
func (s *testSession) Commit()                                     { s.commits++ }

type testClaim struct {
	sarama.ConsumerGroupClaim
	messages chan *sarama.ConsumerMessage
}

func (c testClaim) Messages() <-chan *sarama.ConsumerMessage { return c.messages }
func (testClaim) Topic() string                              { return "topic" }

func TestMessageAcknowledgment(t *testing.T) {
	for _, name := range []string{"success", "error"} {
		t.Run(name, func(t *testing.T) {
			group := &ConsumerGroup{consumerMessageHandler: func(context.Context, string, *sarama.ConsumerMessage) error {
				if name == "error" {
					return errors.New("retry me")
				}
				return nil
			}}
			messages := make(chan *sarama.ConsumerMessage, 1)
			messages <- &sarama.ConsumerMessage{Topic: "topic", Offset: 42}
			close(messages)
			session := &testSession{}
			err := group.ConsumeClaim(session, testClaim{messages: messages})
			if name == "error" {
				if err == nil || session.marks != 0 || session.commits != 0 {
					t.Fatalf("failed message acknowledged: %+v, %v", session, err)
				}
			} else {
				if err != nil || session.marks != 1 || session.commits != 0 {
					t.Fatalf("successful message not acknowledged: %+v, %v", session, err)
				}
			}
		})
	}
}

func TestProducerEncodings(t *testing.T) {
	backend := mocks.NewSyncProducer(t, nil)
	producer := &Producer{topic: "events", producer: backend}
	defer producer.Close()
	for _, payload := range []string{`{"value":"hello"}`, "\n\x05hello", "raw"} {
		want := payload
		backend.ExpectSendMessageWithMessageCheckerFunctionAndSucceed(func(message *sarama.ProducerMessage) error {
			if message.Topic != "events" {
				return errors.New("wrong topic")
			}
			key, _ := message.Key.Encode()
			value, _ := message.Value.Encode()
			if string(key) != "key" || string(value) != want {
				return errors.New("wrong message encoding")
			}
			return nil
		})
	}
	if _, _, err := producer.Push(map[string]string{"value": "hello"}, "key"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := producer.EnQueue(wrapperspb.String("hello"), "key"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := producer.PushBuffer([]byte("raw"), "key"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := producer.EnQueue(nil, "key"); err == nil {
		t.Fatal("accepted nil protobuf message")
	}
	if _, _, err := (*Producer)(nil).PushBuffer(nil, "key"); err == nil {
		t.Fatal("accepted uninitialized producer")
	}
}

type monitorClient struct{ sarama.Client }

func (monitorClient) Partitions(string) ([]int32, error)            { return []int32{0}, nil }
func (monitorClient) GetOffset(string, int32, int64) (int64, error) { return 10, nil }

type monitorAdmin struct {
	sarama.ClusterAdmin
	offset int64
	err    sarama.KError
}

func (a monitorAdmin) ListConsumerGroupOffsets(string, map[string][]int32) (*sarama.OffsetFetchResponse, error) {
	return &sarama.OffsetFetchResponse{Blocks: map[string]map[int32]*sarama.OffsetFetchResponseBlock{"topic": {0: {Offset: a.offset, Err: a.err}}}}, nil
}

func TestMonitorOffsetsAndCancellation(t *testing.T) {
	for _, tc := range []struct {
		name        string
		offset      int64
		brokerError sarama.KError
		want        error
	}{
		{"at target", 10, sarama.ErrNoError, nil},
		{"beyond target", 11, sarama.ErrNoError, nil},
		{"broker failure", 10, sarama.ErrGroupAuthorizationFailed, sarama.ErrGroupAuthorizationFailed},
		{"pending", 9, sarama.ErrNoError, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			monitor := &KafkaMonitor{client: monitorClient{}, admin: monitorAdmin{offset: tc.offset, err: tc.brokerError}}
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			if err := monitor.WaitUntilTopicConsumedContext(ctx, "topic", "group"); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

type countingConsumer struct {
	testConsumer
	calls atomic.Int32
}

func (c *countingConsumer) Consume(ctx context.Context, _ []string, _ sarama.ConsumerGroupHandler) error {
	c.calls.Add(1)
	<-ctx.Done()
	return ctx.Err()
}

func TestConcurrentStartModesAndClose(t *testing.T) {
	for range 100 {
		initial, cancelInitial := context.WithCancel(context.Background())
		parent, cancelParent := context.WithCancel(context.Background())
		cancelled, cancelBeforeStart := context.WithCancel(context.Background())
		cancelBeforeStart()
		backend := new(countingConsumer)
		group := &ConsumerGroup{ConsumerGroup: backend, ctx: initial, cancel: cancelInitial, done: make(chan struct{})}
		var callers sync.WaitGroup
		for range 4 {
			callers.Go(group.Start)
			callers.Go(func() { group.StartContext(parent) })
			callers.Go(func() { group.StartContext(cancelled) })
			callers.Go(group.Close)
		}
		finished := make(chan struct{})
		go func() { callers.Wait(); close(finished) }()
		select {
		case <-finished:
		case <-time.After(time.Second):
			cancelParent()
			t.Fatal("concurrent startup/close did not finish")
		}
		cancelParent()
		if backend.calls.Load() > 1 || backend.closes.Load() != 1 || group.Err() != nil {
			t.Fatalf("unexpected lifecycle: calls=%d closes=%d error=%v", backend.calls.Load(), backend.closes.Load(), group.Err())
		}
		select {
		case <-group.Done():
		default:
			t.Fatal("close returned before Done")
		}
	}
}
