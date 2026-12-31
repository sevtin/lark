package xkfk

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/IBM/sarama"

	"lark/pkg/conf"
)

type signalConsumer struct{ testConsumer }

func (*signalConsumer) PauseAll()  { fmt.Println("paused") }
func (*signalConsumer) ResumeAll() { fmt.Println("resumed") }

func TestConsumerSignals(t *testing.T) {
	if os.Getenv("XKFK_SIGNAL_TEST") == "1" {
		ctx, cancel := context.WithCancel(context.Background())
		backend := &signalConsumer{}
		group := &ConsumerGroup{ConsumerGroup: backend, ctx: ctx, cancel: cancel, done: make(chan struct{})}
		group.Start()
		fmt.Println("started")
		<-group.Done()
		group.Close()
		if backend.closes.Load() != 1 {
			t.Fatal("consumer was not closed exactly once")
		}
		return
	}

	for _, sig := range []os.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestConsumerSignals$")
			cmd.Env = append(os.Environ(), "XKFK_SIGNAL_TEST=1")
			cmd.Stderr = os.Stderr
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				cancel()
				_ = cmd.Wait()
			}()
			scanner := bufio.NewScanner(stdout)
			read := func(want string) {
				t.Helper()
				if !scanner.Scan() || scanner.Text() != want {
					t.Fatalf("child output = %q, want %q (error: %v)", scanner.Text(), want, scanner.Err())
				}
			}
			send := func(sig os.Signal) {
				t.Helper()
				if err := cmd.Process.Signal(sig); err != nil {
					t.Fatal(err)
				}
			}
			read("started")
			send(syscall.SIGUSR1)
			read("paused")
			send(syscall.SIGUSR1)
			read("resumed")
			send(sig)
			if err := cmd.Wait(); err != nil {
				t.Fatalf("consumer shutdown: %v", err)
			}
		})
	}
}

type sessionConsumer struct {
	testConsumer
	calls int
	err   error
}

func (c *sessionConsumer) Consume(context.Context, []string, sarama.ConsumerGroupHandler) error {
	c.calls++
	if c.calls == 1 {
		return nil // A completed session must be followed by another Consume call.
	}
	return c.err
}

func TestConsumerSessionLoop(t *testing.T) {
	for _, err := range []error{sarama.ErrClosedConsumerGroup, errors.New("consume failed")} {
		t.Run(err.Error(), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			backend := &sessionConsumer{err: err}
			group := &ConsumerGroup{ConsumerGroup: backend, ctx: ctx, cancel: cancel, done: make(chan struct{})}
			group.Start()
			defer group.Close()
			select {
			case <-group.Done():
			case <-time.After(time.Second):
				t.Fatal("consumer did not stop")
			}
			if backend.calls != 2 || backend.closes.Load() != 1 || ctx.Err() == nil {
				t.Fatalf("calls=%d, closes=%d, context error=%v", backend.calls, backend.closes.Load(), ctx.Err())
			}
		})
	}
}

func TestConsumerRejectsUnknownAssignor(t *testing.T) {
	_, err := NewConsumerGroup(&conf.KafkaConsumer{
		Address: []string{"localhost:9092"}, GroupID: "group", Topic: []string{"topic"}, Assignor: "invalid",
	}, func(context.Context, string, *sarama.ConsumerMessage) error { return nil })
	if err == nil {
		t.Fatal("unknown assignor was accepted")
	}
}

func TestConsumerClaimCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	group := &ConsumerGroup{}
	session := &cancelledSession{ctx: ctx}
	if err := group.ConsumeClaim(session, testClaim{messages: make(chan *sarama.ConsumerMessage)}); err != nil {
		t.Fatal(err)
	}
}

type cancelledSession struct {
	sarama.ConsumerGroupSession
	ctx context.Context
}

func (s *cancelledSession) Context() context.Context { return s.ctx }

type contextSession struct {
	testSession
	ctx context.Context
}

func (s *contextSession) Context() context.Context { return s.ctx }

func TestHandlerFailureStopsBeforeLaterMessage(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	failure := errors.New("database unavailable")
	calls := 0
	group := &ConsumerGroup{ctx: ctx, cancel: cancel, consumerMessageHandler: func(context.Context, string, *sarama.ConsumerMessage) error { calls++; return failure }}
	messages := make(chan *sarama.ConsumerMessage, 2)
	messages <- &sarama.ConsumerMessage{Offset: 10}
	messages <- &sarama.ConsumerMessage{Offset: 11}
	close(messages)
	session := &testSession{}
	err := group.ConsumeClaim(session, testClaim{messages: messages})
	if !errors.Is(err, failure) || !errors.Is(group.Err(), failure) || ctx.Err() == nil {
		t.Fatalf("lost terminal callback error: %v", err)
	}
	if calls != 1 || session.marks != 0 {
		t.Fatalf("failed or later message acknowledged: calls=%d marks=%d", calls, session.marks)
	}
}

func TestRebalanceCancelsHandlerWithoutStoppingGroup(t *testing.T) {
	groupCtx, closeGroup := context.WithCancel(context.Background())
	defer closeGroup()
	sessionCtx, cancelSession := context.WithCancel(context.Background())
	defer cancelSession()
	started := make(chan struct{})
	group := &ConsumerGroup{ctx: groupCtx, cancel: closeGroup, consumerMessageHandler: func(ctx context.Context, _ string, _ *sarama.ConsumerMessage) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}}
	messages := make(chan *sarama.ConsumerMessage, 1)
	messages <- &sarama.ConsumerMessage{Offset: 42}
	session := &contextSession{ctx: sessionCtx}
	done := make(chan error, 1)
	go func() { done <- group.ConsumeClaim(session, testClaim{messages: messages}) }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("handler did not start")
	}
	cancelSession()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("handler did not stop on rebalance")
	}
	if group.Err() != nil || groupCtx.Err() != nil || session.marks != 0 {
		t.Fatal("rebalance stopped group or acknowledged cancelled work")
	}
}

func TestCanceledSessionDoesNotAcknowledgeSuccessfulHandler(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	group := &ConsumerGroup{consumerMessageHandler: func(context.Context, string, *sarama.ConsumerMessage) error { cancel(); return nil }}
	messages := make(chan *sarama.ConsumerMessage, 1)
	messages <- &sarama.ConsumerMessage{Offset: 42}
	close(messages)
	session := &contextSession{ctx: ctx}
	if err := group.ConsumeClaim(session, testClaim{messages: messages}); err != nil {
		t.Fatal(err)
	}
	if session.marks != 0 {
		t.Fatal("acknowledged a message after its session was cancelled")
	}
}

func TestStartContextFollowsApplicationCancellation(t *testing.T) {
	parent, cancelParent := context.WithCancel(context.Background())
	groupCtx, cancelGroup := context.WithCancel(context.Background())
	backend := new(testConsumer)
	group := &ConsumerGroup{ConsumerGroup: backend, ctx: groupCtx, cancel: cancelGroup, done: make(chan struct{})}
	group.StartContext(parent)
	cancelParent()
	select {
	case <-group.Done():
	case <-time.After(time.Second):
		t.Fatal("application cancellation did not stop consumer")
	}
	if group.Err() != nil || backend.closes.Load() != 1 {
		t.Fatal("normal cancellation recorded failure or leaked client")
	}
}

type cancelledStartConsumer struct {
	testConsumer
	startedActive atomic.Bool
}

func (c *cancelledStartConsumer) Consume(ctx context.Context, _ []string, _ sarama.ConsumerGroupHandler) error {
	if ctx.Err() == nil {
		c.startedActive.Store(true)
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestAlreadyCancelledStartDoesNotBeginActiveConsumption(t *testing.T) {
	oldProcs := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(oldProcs)
	parent, cancelParent := context.WithCancel(context.Background())
	cancelParent()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	backend := new(cancelledStartConsumer)
	group := &ConsumerGroup{ConsumerGroup: backend, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	group.StartContext(parent)
	select {
	case <-group.Done():
	case <-time.After(time.Second):
		t.Fatal("cancelled consumer did not close")
	}
	if backend.startedActive.Load() {
		t.Fatal("already-cancelled StartContext began active consumption")
	}
}

func TestRebalanceDoesNotHideNonCancellationFailure(t *testing.T) {
	groupCtx, cancelGroup := context.WithCancel(context.Background())
	defer cancelGroup()
	sessionCtx, cancelSession := context.WithCancel(context.Background())
	defer cancelSession()
	failure := errors.New("invalid message payload")
	group := &ConsumerGroup{ctx: groupCtx, cancel: cancelGroup, consumerMessageHandler: func(context.Context, string, *sarama.ConsumerMessage) error {
		cancelSession()
		return failure
	}}
	messages := make(chan *sarama.ConsumerMessage, 1)
	messages <- &sarama.ConsumerMessage{Offset: 42}
	close(messages)
	session := &contextSession{ctx: sessionCtx}
	err := group.ConsumeClaim(session, testClaim{messages: messages})
	if !errors.Is(err, failure) || !errors.Is(group.Err(), failure) {
		t.Fatalf("rebalance swallowed real handler error: return=%v terminal=%v", err, group.Err())
	}
	if session.marks != 0 {
		t.Fatal("acknowledged a failed message")
	}
}

func TestRebalanceAllowsWrappedCancellation(t *testing.T) {
	groupCtx, cancelGroup := context.WithCancel(context.Background())
	defer cancelGroup()
	sessionCtx, cancelSession := context.WithCancel(context.Background())
	defer cancelSession()
	group := &ConsumerGroup{ctx: groupCtx, cancel: cancelGroup, consumerMessageHandler: func(context.Context, string, *sarama.ConsumerMessage) error {
		cancelSession()
		return fmt.Errorf("write cancelled: %w", sessionCtx.Err())
	}}
	messages := make(chan *sarama.ConsumerMessage, 1)
	messages <- &sarama.ConsumerMessage{Offset: 42}
	close(messages)
	session := &contextSession{ctx: sessionCtx}
	if err := group.ConsumeClaim(session, testClaim{messages: messages}); err != nil {
		t.Fatal(err)
	}
	if group.Err() != nil || groupCtx.Err() != nil || session.marks != 0 {
		t.Fatal("normal cancellation stopped the group or acknowledged unfinished work")
	}
}

type parentContextConsumer struct {
	testConsumer
	ready             chan struct{}
	resume            chan struct{}
	activeAfterCancel atomic.Bool
}

func (c *parentContextConsumer) Consume(ctx context.Context, _ []string, _ sarama.ConsumerGroupHandler) error {
	close(c.ready)
	<-c.resume
	if ctx.Err() == nil {
		c.activeAfterCancel.Store(true)
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestStartContextCancellationReachesActiveConsumerSynchronously(t *testing.T) {
	oldProcs := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(oldProcs)
	parent, cancelParent := context.WithCancel(context.Background())
	defer cancelParent()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	backend := &parentContextConsumer{ready: make(chan struct{}), resume: make(chan struct{})}
	group := &ConsumerGroup{ConsumerGroup: backend, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	group.StartContext(parent)
	<-backend.ready
	cancelParent()
	close(backend.resume)
	select {
	case <-group.Done():
	case <-time.After(time.Second):
		t.Fatal("consumer did not stop")
	}
	if backend.activeAfterCancel.Load() {
		t.Fatal("consumer context remained active after parent cancellation completed")
	}
}

func TestRebalanceDoesNotHideJoinedBusinessFailure(t *testing.T) {
	groupCtx, cancelGroup := context.WithCancel(context.Background())
	defer cancelGroup()
	sessionCtx, cancelSession := context.WithCancel(context.Background())
	defer cancelSession()
	failure := errors.New("failed to preserve operation receipt")
	joined := fmt.Errorf("write failed: %w", errors.Join(context.Canceled, failure))
	group := &ConsumerGroup{ctx: groupCtx, cancel: cancelGroup, consumerMessageHandler: func(context.Context, string, *sarama.ConsumerMessage) error {
		cancelSession()
		return joined
	}}
	messages := make(chan *sarama.ConsumerMessage, 1)
	messages <- &sarama.ConsumerMessage{Offset: 42}
	close(messages)
	session := &contextSession{ctx: sessionCtx}
	err := group.ConsumeClaim(session, testClaim{messages: messages})
	if !errors.Is(err, failure) || !errors.Is(group.Err(), failure) {
		t.Fatalf("joined business failure was swallowed: return=%v terminal=%v", err, group.Err())
	}
	if session.marks != 0 {
		t.Fatal("acknowledged a failed message")
	}
}

func TestUnexpectedClosedBackendIsReported(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	backend := &sessionConsumer{err: sarama.ErrClosedConsumerGroup}
	group := &ConsumerGroup{ConsumerGroup: backend, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	group.StartContext(context.Background())
	select {
	case <-group.Done():
	case <-time.After(time.Second):
		t.Fatal("consumer did not stop")
	}
	if !errors.Is(group.Err(), sarama.ErrClosedConsumerGroup) {
		t.Fatalf("unexpected backend shutdown reported as success: %v", group.Err())
	}
}

type contextRecordingConsumer struct {
	testConsumer
	seen chan context.Context
}

func (c *contextRecordingConsumer) Consume(ctx context.Context, _ []string, _ sarama.ConsumerGroupHandler) error {
	c.seen <- ctx
	<-ctx.Done()
	return ctx.Err()
}

func TestStartContextPreservesDeadlineAndValues(t *testing.T) {
	type traceKey struct{}
	deadline := time.Now().Add(5 * time.Second)
	parent, cancelParent := context.WithDeadline(context.WithValue(context.Background(), traceKey{}, "trace-42"), deadline)
	defer cancelParent()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	backend := &contextRecordingConsumer{seen: make(chan context.Context, 1)}
	group := &ConsumerGroup{ConsumerGroup: backend, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	group.StartContext(parent)
	defer group.Close()
	select {
	case received := <-backend.seen:
		got, ok := received.Deadline()
		if !ok || !got.Equal(deadline) || received.Value(traceKey{}) != "trace-42" {
			t.Fatal("application context deadline or values were lost")
		}
	case <-time.After(time.Second):
		t.Fatal("consumer did not start")
	}
}

func TestRebalanceAllowsJoinedCancellationOnly(t *testing.T) {
	groupCtx, cancelGroup := context.WithCancel(context.Background())
	defer cancelGroup()
	sessionCtx, cancelSession := context.WithCancel(context.Background())
	defer cancelSession()
	group := &ConsumerGroup{ctx: groupCtx, cancel: cancelGroup, consumerMessageHandler: func(context.Context, string, *sarama.ConsumerMessage) error {
		cancelSession()
		return errors.Join(context.Canceled, fmt.Errorf("query cancelled: %w", context.Canceled))
	}}
	messages := make(chan *sarama.ConsumerMessage, 1)
	messages <- &sarama.ConsumerMessage{Offset: 42}
	close(messages)
	session := &contextSession{ctx: sessionCtx}
	if err := group.ConsumeClaim(session, testClaim{messages: messages}); err != nil {
		t.Fatal(err)
	}
	if group.Err() != nil || groupCtx.Err() != nil || session.marks != 0 {
		t.Fatal("pure cancellation was treated as a business failure")
	}
}

type cleanupFailureConsumer struct {
	testConsumer
	ready chan struct{}
	err   error
}

func (c *cleanupFailureConsumer) Consume(ctx context.Context, _ []string, _ sarama.ConsumerGroupHandler) error {
	close(c.ready)
	<-ctx.Done()
	return c.err
}

func TestCloseDoesNotHideConsumeCleanupFailure(t *testing.T) {
	for _, joined := range []bool{false, true} {
		t.Run(fmt.Sprintf("joined=%v", joined), func(t *testing.T) {
			failure := errors.New("final offset commit failed")
			result := error(failure)
			if joined {
				result = errors.Join(context.Canceled, failure)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			backend := &cleanupFailureConsumer{ready: make(chan struct{}), err: result}
			group := &ConsumerGroup{ConsumerGroup: backend, ctx: ctx, cancel: cancel, done: make(chan struct{})}
			group.StartContext(context.Background())
			<-backend.ready
			group.Close()
			if !errors.Is(group.Err(), failure) {
				t.Fatalf("shutdown swallowed Consume cleanup failure: %v", group.Err())
			}
		})
	}
}

func TestPartitionFailureCancelsOtherInflightPartition(t *testing.T) {
	groupCtx, cancelGroup := context.WithCancel(context.Background())
	defer cancelGroup()
	firstCtx, cancelFirst := context.WithCancel(groupCtx)
	defer cancelFirst()
	secondCtx, cancelSecond := context.WithCancel(groupCtx)
	defer cancelSecond()
	secondStarted := make(chan struct{})
	failure := errors.New("partition zero failed")
	group := &ConsumerGroup{ctx: groupCtx, cancel: cancelGroup, consumerMessageHandler: func(ctx context.Context, _ string, message *sarama.ConsumerMessage) error {
		if message.Partition == 0 {
			<-secondStarted
			return failure
		}
		close(secondStarted)
		<-ctx.Done()
		return ctx.Err()
	}}
	firstMessages := make(chan *sarama.ConsumerMessage, 1)
	firstMessages <- &sarama.ConsumerMessage{Partition: 0, Offset: 10}
	close(firstMessages)
	secondMessages := make(chan *sarama.ConsumerMessage, 1)
	secondMessages <- &sarama.ConsumerMessage{Partition: 1, Offset: 20}
	close(secondMessages)
	firstSession := &contextSession{ctx: firstCtx}
	secondSession := &contextSession{ctx: secondCtx}
	firstDone, secondDone := make(chan error, 1), make(chan error, 1)
	go func() { firstDone <- group.ConsumeClaim(firstSession, testClaim{messages: firstMessages}) }()
	go func() { secondDone <- group.ConsumeClaim(secondSession, testClaim{messages: secondMessages}) }()
	select {
	case err := <-firstDone:
		if !errors.Is(err, failure) {
			t.Fatalf("lost original partition failure: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("failed partition did not exit")
	}
	select {
	case err := <-secondDone:
		if err != nil {
			t.Fatalf("cancelled sibling reported terminal failure: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("sibling partition was not cancelled")
	}
	if !errors.Is(group.Err(), failure) || firstSession.marks != 0 || secondSession.marks != 0 {
		t.Fatal("lost terminal failure or acknowledged unfinished partition work")
	}
}
