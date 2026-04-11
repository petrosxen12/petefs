package main

import (
	"os"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var rootCmd = &cobra.Command{
	Use:   "petefs [mountpoint]",
	Short: "PeteFS - a FUSE filesystem with extension-based organization",
	Long: `PeteFS is a FUSE filesystem that automatically organizes files
by their extension. It supports in-memory and PostgreSQL metadata backends,
disk-backed blob storage, and full observability via OpenTelemetry.`,
	Args:    cobra.ExactArgs(1),
	Version: version,
	// TODO(human): Implement the RunE function for the root command.
	// This function should:
	//   1. Call initLogger(), initTracing(ctx), initMetrics(ctx) and defer their shutdowns
	//   2. Get the mountpoint from args[0]
	//   3. Mount the FUSE filesystem (fuse.Mount + fuse.Unmount cleanup)
	//   4. Set up signal handling for graceful shutdown (SIGINT, SIGTERM)
	//   5. Create the FS via NewFS() and serve it with fs.Serve
	//
	// Hint: most of the logic already exists in the current main() — you are
	// migrating it into a Cobra RunE handler that returns an error instead of
	// calling log.Fatal directly.
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()

		// Initialize logger, tracing, and metrics.
		initLogger()

		tracingShutdown, err := initTracing(ctx)
		if err != nil {
			return err
		}
		defer tracingShutdown(ctx)
		fsLogger.Info().Msg("Tracing initialized")

		metricsShutdown, err := initMetrics(ctx)
		if err != nil {
			return err
		}
		defer metricsShutdown(ctx)
		fsLogger.Info().Msg("Metrics initialized")

		mountpoint := args[0]
		fsLogger.Info().Str("mountpoint", mountpoint).Msg("Mounting PeteFS")

		if err := mountAndServeFS(ctx, mountpoint); err != nil {
			return err
		}

		fsLogger.Info().Msg("PeteFS shutdown complete")
		return nil
	},
}

func init() {
	// Override Cobra's default version template to use our multi-line format.
	rootCmd.SetVersionTemplate("{{.Version}}\n")

	// Persistent flags are available to this command and all subcommands.
	pflags := rootCmd.PersistentFlags()
	pflags.String("log-level", "", "log level (debug, info, warn, error)")
	pflags.String("data-dir", "", "directory for disk-backed file blobs")
	pflags.String("metadata-backend", "", "metadata backend (memory or postgres)")
	pflags.String("pg-dsn", "", "PostgreSQL DSN (used with --metadata-backend=postgres)")

	// Bind each flag to its corresponding Viper key so CLI flags override env vars.
	viper.BindPFlag("PETEFS_LOG_LEVEL", pflags.Lookup("log-level"))
	viper.BindPFlag("PETEFS_DATA_DIR", pflags.Lookup("data-dir"))
	viper.BindPFlag("PETEFS_METADATA_BACKEND", pflags.Lookup("metadata-backend"))
	viper.BindPFlag("PETEFS_PG_DSN", pflags.Lookup("pg-dsn"))
}

// Execute is the single entry point called from main().
func Execute() {
	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}
