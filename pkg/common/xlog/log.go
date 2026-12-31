package xlog

import (
	"fmt"
	"os"
	"sync"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

var defaultLogger struct {
	sync.RWMutex
	logger *Logger
}

func init() {
	// Package functions work before explicit initialization, without a config file.
	core := newConsoleCore(Config{}, os.Stderr)
	defaultLogger.logger = &Logger{SugaredLogger: zap.New(core, zap.AddCaller(), zap.AddCallerSkip(2)).Sugar()}
}

// Init replaces the default logger after successfully creating a new one.
// It is safe to call concurrently with the package logging functions.
func Init(cfg Config) error {
	defaultLogger.Lock()
	defer defaultLogger.Unlock()
	logger, err := New(cfg)
	if err != nil {
		return err
	}
	logger.SugaredLogger = logger.WithOptions(zap.AddCallerSkip(2))
	previous := defaultLogger.logger
	defaultLogger.logger = logger
	return previous.Close()
}

// Sync flushes the default logger, including console output when enabled.
func Sync() error {
	defaultLogger.RLock()
	defer defaultLogger.RUnlock()
	return defaultLogger.logger.Sync()
}

func Debug(args ...any) {
	logMessage(zap.DebugLevel, fmt.Sprint(args...))
}

func Debugf(format string, args ...any) {
	logMessage(zap.DebugLevel, formatMessage(format, args...))
}

func Info(args ...any) {
	logMessage(zap.InfoLevel, fmt.Sprint(args...))
}

func Infof(format string, args ...any) {
	logMessage(zap.InfoLevel, formatMessage(format, args...))
}

func Warn(args ...any) {
	logMessage(zap.WarnLevel, fmt.Sprint(args...))
}

func Warnf(format string, args ...any) {
	logMessage(zap.WarnLevel, formatMessage(format, args...))
}

func Error(args ...any) {
	logMessage(zap.ErrorLevel, fmt.Sprint(args...))
}

func Errorf(format string, args ...any) {
	logMessage(zap.ErrorLevel, formatMessage(format, args...))
}

func logMessage(level zapcore.Level, message string) {
	defaultLogger.RLock()
	defer defaultLogger.RUnlock()
	defaultLogger.logger.Log(level, message)
}

// Close closes the default logger's files after pending writes finish.
// Call it before exiting the application. Init can install a new logger afterward.
func Close() error {
	defaultLogger.Lock()
	defer defaultLogger.Unlock()
	return defaultLogger.logger.Close()
}

// Format user values before taking the lifecycle lock: String and Error
// methods may themselves log or trigger logger reconfiguration.
func formatMessage(format string, args ...any) string {
	if format == "" {
		return fmt.Sprint(args...)
	}
	if len(args) == 0 {
		return format
	}
	return fmt.Sprintf(format, args...)
}
