package observability

import (
	"os"
	"strings"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/spf13/viper"
)

var (
	FsLogger    zerolog.Logger
	ReadLogger  zerolog.Logger
	WriteLogger zerolog.Logger
)

func InitLogger() {
	viper.AutomaticEnv()
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	viper.SetDefault("PETEFS_LOG_LEVEL", "info")

	output := zerolog.ConsoleWriter{
		Out:        os.Stderr,
		TimeFormat: "15:04:05",
		NoColor:    false,
	}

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
		level = zerolog.InfoLevel
	}

	baseLogger := zerolog.New(output).
		Level(level).
		With().
		Timestamp().
		Logger()

	FsLogger = baseLogger.With().Str("component", "fs").Logger()
	ReadLogger = baseLogger.With().Str("component", "read").Logger()
	WriteLogger = baseLogger.With().Str("component", "write").Logger()

	log.Logger = baseLogger

	FsLogger.Info().
		Str("level", level.String()).
		Msg("Logger initialized")
}
