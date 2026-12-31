package xlog

import (
	"errors"

	"github.com/themulle/lumberjack/v2"
	"go.uber.org/zap"
)

// Logger owns its log files and exposes the standard Zap logging methods.
// Derived loggers share these files and must not outlive their owner.
type Logger struct {
	*zap.SugaredLogger
	writers []*lumberjack.Logger
}

// Close releases the files and waits for rotation workers to finish.
// Stop using this logger and its derived loggers before calling Close.
func (l *Logger) Close() error {
	var err error
	for _, writer := range l.writers {
		err = errors.Join(err, writer.Close())
	}
	return err
}
