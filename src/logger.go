package main

import (
	"os"
	"strings"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/spf13/viper"
)

// Component-specific loggers for better organization
var (
	fsLogger    zerolog.Logger // Filesystem core operations
	readLogger  zerolog.Logger // Read operations (Attr, Open, Lookup, ReadDirAll, Read)
	writeLogger zerolog.Logger // Write operations (Create, Mkdir, Write)
)

// initLogger sets up structured logging with zerolog.
// Log level can be controlled via PETEFS_LOG_LEVEL environment variable:
//   - debug: Show all operations with detailed info
//   - info:  Show important operations (creates, writes)
//   - warn:  Show warnings and errors only
//   - error: Show errors only
func initLogger() {
	ensureConfig()

	// Configure pretty console output with colors
	output := zerolog.ConsoleWriter{
		Out:        os.Stderr,
		TimeFormat: "15:04:05",
		NoColor:    false,
	}

	// Set log level from environment variable (default: info)
	logLevel := strings.ToLower(viper.GetString("PETEFS_LOG_LEVEL"))
	var level zerolog.Level

	switch logLevel {
	case "debug":
		level = zerolog.DebugLevel
	case "info":
		level = zerolog.InfoLevel
	case "warn", "warning":
		level = zerolog.WarnLevel
	case "error":
		level = zerolog.ErrorLevel
	case "silent", "none":
		level = zerolog.Disabled
	default:
		level = zerolog.InfoLevel // Default to info
	}

	// Create base logger
	baseLogger := zerolog.New(output).
		Level(level).
		With().
		Timestamp().
		Logger()

	// Create component-specific loggers with context
	fsLogger = baseLogger.With().Str("component", "fs").Logger()
	readLogger = baseLogger.With().Str("component", "read").Logger()
	writeLogger = baseLogger.With().Str("component", "write").Logger()

	// Set global logger
	log.Logger = baseLogger

	// Log initialization
	fsLogger.Info().
		Str("level", level.String()).
		Msg("Logger initialized")
}
