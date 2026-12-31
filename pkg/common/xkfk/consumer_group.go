package xkfk

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/IBM/sarama"

	"lark/pkg/conf"
)

type ConsumerMessageHandler func(ctx context.Context, topic string, msg *sarama.ConsumerMessage) error

// ConsumerRunner is the consumer lifecycle owned by an application.
type ConsumerRunner interface {
	StartContext(ctx context.Context)
	Done() <-chan struct{}
	Err() error
	Close()
}

type ConsumerGroupFactory func(cfg *conf.KafkaConsumer, handler ConsumerMessageHandler) (ConsumerRunner, error)

type ConsumerGroup struct {
	sarama.ConsumerGroup
	topics                 []string
	consumerMessageHandler ConsumerMessageHandler
	ctx                    context.Context
	cancel                 context.CancelFunc
	done                   chan struct{}
	closeOnce              sync.Once
	lifecycleMu            sync.Mutex
	started                bool
	errorMu                sync.Mutex
	terminalError          error
}

func NewConsumerGroup(cfg *conf.KafkaConsumer, handler ConsumerMessageHandler) (*ConsumerGroup, error) {
	if cfg == nil {
		return nil, errors.New("kafka consumer config is nil")
	}
	if handler == nil {
		return nil, errors.New("kafka consumer message handler is nil")
	}
	config, err := consumerConfig(*cfg)
	if err != nil {
		return nil, err
	}

	consumerGroup, err := sarama.NewConsumerGroup(cfg.Address, cfg.GroupID, config)
	if err != nil {
		return nil, fmt.Errorf("create kafka consumer group: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	group := &ConsumerGroup{
		ConsumerGroup:          consumerGroup,
		topics:                 append([]string(nil), cfg.Topic...),
		consumerMessageHandler: handler,
		ctx:                    ctx,
		cancel:                 cancel,
		done:                   make(chan struct{}),
	}
	if cfg.ReturnErrors {
		go group.reportErrors()
	}
	return group, nil
}

// Start starts consumption in the background. SIGINT (Ctrl+C or kill -2) and
// SIGTERM stop consumption; SIGUSR1 toggles pause/resume for this group.
// Call Close to wait for shutdown before the process exits.
func (mc *ConsumerGroup) Start() {
	mc.start(context.Background(), true)
}

// StartContext lets the application own cancellation instead of installing OS signal handlers.
func (mc *ConsumerGroup) StartContext(ctx context.Context) {
	mc.start(ctx, false)
}

func (mc *ConsumerGroup) start(ctx context.Context, handleSignals bool) {
	if mc == nil || mc.ConsumerGroup == nil {
		return
	}
	mc.lifecycleMu.Lock()
	defer mc.lifecycleMu.Unlock()
	if mc.started || mc.ctx.Err() != nil {
		return
	}
	// No consumption goroutine exists yet; replace the construction-time context.
	mc.cancel()
	mc.ctx, mc.cancel = context.WithCancel(ctx)
	mc.started = true
	var signals, pauseSignals chan os.Signal
	if handleSignals {
		signals = make(chan os.Signal, 1)
		signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
		pauseSignals = make(chan os.Signal, 1)
		signal.Notify(pauseSignals, syscall.SIGUSR1)
	}
	go mc.consume(signals, pauseSignals)
}

// Err reports the first terminal Consume or handler failure; normal cancellation returns nil.
func (mc *ConsumerGroup) Err() error {
	mc.errorMu.Lock()
	defer mc.errorMu.Unlock()
	return mc.terminalError
}
func (mc *ConsumerGroup) fail(err error) {
	mc.errorMu.Lock()
	if mc.terminalError == nil {
		mc.terminalError = err
	}
	mc.errorMu.Unlock()
	if mc.cancel != nil {
		mc.cancel()
	}
}

func (mc *ConsumerGroup) reportErrors() {
	for err := range mc.Errors() {
		slog.Error("kafka consumer error", "error", err)
	}
}

func (mc *ConsumerGroup) consume(signals, pauseSignals chan os.Signal) {
	defer mc.closeConsumer()
	if signals != nil {
		defer signal.Stop(signals)
		defer signal.Stop(pauseSignals)
	}

	consumed := make(chan struct{})
	go func() {
		defer close(consumed)
		// A rebalance ends the current session, so Consume must run in a loop.
		for mc.ctx.Err() == nil {
			err := mc.ConsumerGroup.Consume(mc.ctx, mc.topics, mc)
			if err != nil {
				if cancellation := mc.ctx.Err(); cancellation != nil && onlyCancellation(err, cancellation) {
					return
				}
				slog.Error("kafka consume", "error", err)
				mc.fail(err)
				return
			}
		}
	}()

	paused := false
running:
	for {
		select {
		case <-mc.ctx.Done():
			break running
		case <-consumed:
			break running
		case sig := <-signals:
			slog.Info("stopping kafka consumer", "signal", sig)
			break running
		case <-pauseSignals:
			if paused {
				mc.ResumeAll()
			} else {
				mc.PauseAll()
			}
			paused = !paused
			slog.Info("kafka consumption flow changed", "paused", paused)
		}
	}
	mc.cancel()
	<-consumed
}

// Close cancels consumption, waits for the active session, and closes the client.
func (mc *ConsumerGroup) Close() {
	if mc == nil || mc.ConsumerGroup == nil {
		return
	}
	mc.lifecycleMu.Lock()
	mc.cancel()
	started := mc.started
	mc.lifecycleMu.Unlock()
	if started {
		<-mc.done
	} else {
		mc.closeConsumer()
	}
}

// Done is closed after the consumer client has been closed.
func (mc *ConsumerGroup) Done() <-chan struct{} {
	return mc.done
}

func (mc *ConsumerGroup) closeConsumer() {
	mc.closeOnce.Do(func() {
		defer close(mc.done)
		if err := mc.ConsumerGroup.Close(); err != nil {
			slog.Error("close kafka consumer group", "error", err)
		}
	})
}

// Setup is run at the beginning of a new session, before ConsumeClaim
func (mc *ConsumerGroup) Setup(sarama.ConsumerGroupSession) error {
	slog.Info("kafka consumer session ready", "topics", mc.topics)
	return nil
}

// Cleanup is run at the end of a session, once all ConsumeClaim goroutines have exited
func (mc *ConsumerGroup) Cleanup(sarama.ConsumerGroupSession) error {
	return nil
}

// ConsumeClaim must start a consumer loop of ConsumerGroupClaim's Messages().
// Once the Messages() channel is closed, the Handler must finish its processing
// loop and exit.
func (mc *ConsumerGroup) ConsumeClaim(session sarama.ConsumerGroupSession, claim sarama.ConsumerGroupClaim) error {
	for {
		select {
		case msg, ok := <-claim.Messages():
			if !ok {
				return nil
			}
			if err := session.Context().Err(); err != nil {
				return nil
			}
			if err := mc.consumerMessageHandler(session.Context(), claim.Topic(), msg); err != nil {
				if sessionErr := session.Context().Err(); sessionErr != nil && onlyCancellation(err, sessionErr) {
					return nil
				}
				mc.fail(err)
				return err
			}
			if session.Context().Err() != nil {
				return nil
			}
			session.MarkMessage(msg, "")
		case <-session.Context().Done():
			return nil
		}
	}
}

// onlyCancellation keeps a joined business failure from being hidden by cancellation.
func onlyCancellation(err error, cancellation error) bool {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		causes := joined.Unwrap()
		if len(causes) == 0 {
			return false
		}
		for _, cause := range causes {
			if !onlyCancellation(cause, cancellation) {
				return false
			}
		}
		return true
	}
	if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		if cause := wrapped.Unwrap(); cause != nil {
			return onlyCancellation(cause, cancellation)
		}
	}
	return errors.Is(err, cancellation)
}
