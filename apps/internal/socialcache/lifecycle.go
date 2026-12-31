package socialcache

import (
	"context"

	"go.uber.org/fx"

	"lark/domain/cache"
)

// RegisterDeletes resumes durable delayed deletes after restart and stops before Redis closes.
func RegisterDeletes(lifecycle fx.Lifecycle, queries cache.SocialQueryCache) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	lifecycle.Append(fx.Hook{
		OnStart: func(context.Context) error {
			go func() {
				defer close(done)
				queries.RunDeletes(ctx)
			}()
			return nil
		},
		OnStop: func(stop context.Context) error {
			cancel()
			select {
			case <-done:
				return nil
			case <-stop.Done():
				return stop.Err()
			}
		},
	})
}
