package main

import (
	"strings"
	"sync"

	"github.com/spf13/viper"
)

var configOnce sync.Once

func ensureConfig() {
	configOnce.Do(func() {
		viper.AutomaticEnv()
		viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))

		viper.SetDefault("PETEFS_LOG_LEVEL", "info")
		viper.SetDefault("PETEFS_TRACING", true)
		viper.SetDefault("PETEFS_TRACE_STDOUT", false)
		viper.SetDefault("OTEL_EXPORTER_OTLP_ENDPOINT", "http://localhost:4318")
		viper.SetDefault("PETEFS_METRICS", true)
		viper.SetDefault("PETEFS_METRICS_PORT", "2223")
		viper.SetDefault("PETEFS_DATA_DIR", "./.petefs-data")
		viper.SetDefault("PETEFS_METADATA_BACKEND", string(MetadataBackendMemory))
		viper.SetDefault("PETEFS_PG_DSN", "")
	})
}
