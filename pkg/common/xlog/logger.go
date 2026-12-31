package xlog

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/themulle/lumberjack/v2"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"gopkg.in/yaml.v3"
)

const (
	LowercaseLevelEncoder      = "Lowercase"
	LowercaseColorLevelEncoder = "LowercaseColor"
	CapitalLevelEncoder        = "Capital"
	CapitalColorLevelEncoder   = "CapitalColor"
)

// Config configures a logger. Existing YAML field names are retained.
type Config struct {
	Encoder       string         `yaml:"encoder"`
	Path          string         `yaml:"path"`
	Directory     string         `yaml:"directory"`
	ShowLine      bool           `yaml:"show_line"`
	EncodeLevel   string         `yaml:"encode_level"`
	StacktraceKey string         `yaml:"stacktrace_key"` // Nonempty enables stacks at Error and above.
	LogStdout     bool           `yaml:"log_stdout"`
	Rotation      RotationConfig `yaml:"segment"`
}

// RotationConfig controls log file rotation. Zero values use lumberjack defaults.
type RotationConfig struct {
	MaxSize    int  `yaml:"max_size"`    // Megabytes per file.
	MaxAge     int  `yaml:"max_age"`     // Days to retain old files.
	MaxBackups int  `yaml:"max_backups"` // Number of old files to retain.
	Compress   bool `yaml:"compress"`
}

// LoadConfig reads a logger configuration from a YAML file.
func LoadConfig(filename string) (Config, error) {
	var cfg Config
	data, err := os.ReadFile(filename)
	if err != nil {
		return cfg, fmt.Errorf("read log config: %w", err)
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("decode log config: %w", err)
	}
	return cfg, nil
}

// New creates a logger with separate files for each level. It does not change
// the default logger, standard library logging, stderr, or signal handling.
// Close the returned logger when it is no longer needed.
func New(cfg Config) (*Logger, error) {
	if cfg.Encoder != "" && cfg.Encoder != "console" && cfg.Encoder != "json" {
		return nil, fmt.Errorf("unsupported log encoder %q", cfg.Encoder)
	}
	if cfg.Rotation.MaxSize < 0 || cfg.Rotation.MaxAge < 0 || cfg.Rotation.MaxBackups < 0 {
		return nil, fmt.Errorf("log rotation limits must not be negative")
	}
	directory := filepath.Join(cfg.Path, cfg.Directory)
	if err := os.MkdirAll(directory, 0755); err != nil {
		return nil, fmt.Errorf("create log directory: %w", err)
	}

	logger := &Logger{}
	var cores []zapcore.Core
	for _, level := range []zapcore.Level{zap.DebugLevel, zap.InfoLevel, zap.WarnLevel, zap.ErrorLevel, zap.DPanicLevel} {
		filename := level.String() + ".log"
		if level == zap.DPanicLevel {
			filename = "panic.log"
		}
		filename = filepath.Join(directory, filename)
		writer := &lumberjack.Logger{
			Filename:   filename,
			MaxSize:    cfg.Rotation.MaxSize,
			MaxAge:     cfg.Rotation.MaxAge,
			MaxBackups: cfg.Rotation.MaxBackups,
			Compress:   cfg.Rotation.Compress,
		}
		logger.writers = append(logger.writers, writer)
		enabled := zap.LevelEnablerFunc(func(l zapcore.Level) bool {
			return l == level || (level == zap.DPanicLevel && l > level)
		})
		cores = append(cores, zapcore.NewCore(newEncoder(cfg), writer, enabled))
	}
	if cfg.LogStdout {
		cores = append(cores, newConsoleCore(cfg, os.Stdout))
	}

	var options []zap.Option
	if cfg.ShowLine {
		options = append(options, zap.AddCaller())
	}
	if cfg.StacktraceKey != "" {
		options = append(options, zap.AddStacktrace(zap.ErrorLevel))
	}
	logger.SugaredLogger = zap.New(zapcore.NewTee(cores...), options...).Sugar()
	return logger, nil
}

// Match Zap's advanced configuration example for standard output streams.
func newConsoleCore(cfg Config, output *os.File) zapcore.Core {
	return zapcore.NewCore(newEncoder(cfg), zapcore.Lock(output), zap.DebugLevel)
}

func newEncoder(cfg Config) zapcore.Encoder {
	config := zapcore.EncoderConfig{
		MessageKey:     "message",
		LevelKey:       "level",
		TimeKey:        "time",
		NameKey:        "logger",
		CallerKey:      "caller",
		StacktraceKey:  cfg.StacktraceKey,
		LineEnding:     zapcore.DefaultLineEnding,
		EncodeTime:     zapcore.TimeEncoderOfLayout("[2006-01-02 15:04:05.000]"),
		EncodeDuration: zapcore.SecondsDurationEncoder,
		EncodeCaller:   zapcore.ShortCallerEncoder,
		EncodeName:     zapcore.FullNameEncoder,
		EncodeLevel:    zapcore.LowercaseLevelEncoder,
	}
	switch cfg.EncodeLevel {
	case LowercaseColorLevelEncoder:
		config.EncodeLevel = zapcore.LowercaseColorLevelEncoder
	case CapitalLevelEncoder:
		config.EncodeLevel = zapcore.CapitalLevelEncoder
	case CapitalColorLevelEncoder:
		config.EncodeLevel = zapcore.CapitalColorLevelEncoder
	}
	if cfg.Encoder == "json" {
		return zapcore.NewJSONEncoder(config)
	}
	return zapcore.NewConsoleEncoder(config)
}
