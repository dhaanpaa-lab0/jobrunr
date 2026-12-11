// Package cmd is the jobrunr command line, built on cobra and viper.
package cmd

import (
	"fmt"
	"log"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"nexussds.com/jobrunr/app/config"
)

var cfgFile string

var rootCmd = &cobra.Command{
	Use:   "jobrunr",
	Short: "Job Runner - run tools and scripts as queued jobs",
	Long: `Job Runner serves a web UI and JSON API for running tools as queued jobs.

Settings come from flags, JOBRUNR_* environment variables, a .env file, or a
jobrunr.yaml/.json/.toml config file (in that order of precedence).
Running without a subcommand is the same as "jobrunr serve".`,
	SilenceUsage: true,
	PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
		// Real environment wins over .env, so load it before reading config.
		config.LoadDotEnv()
		used, err := config.ReadConfigFile(cfgFile)
		if err != nil {
			return fmt.Errorf("reading config file: %w", err)
		}
		if used != "" {
			log.Printf("config: loaded %s", used)
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, _ []string) error { return serve() },
}

// Execute runs the CLI.
func Execute() error { return rootCmd.Execute() }

func init() {
	f := rootCmd.PersistentFlags()
	f.StringVar(&cfgFile, "config", "", "config file (default: ./jobrunr.yaml|json|toml if present)")
	f.String("brand", config.DefaultBrand, "product name shown in the UI (JOBRUNR_BRAND)")
	f.String("port", config.DefaultPort, "TCP port to listen on (JOBRUNR_PORT)")
	f.Int("workers", config.DefaultWorkers, "jobs that may run at once (JOBRUNR_WORKERS)")
	f.Int("retention-days", config.DefaultRetentionDays, "delete finished jobs older than this many days; 0 keeps all (JOBRUNR_RETENTION_DAYS)")

	f.Bool("disable-external-editor", false, "never launch local editors for scripts, even on localhost (JOBRUNR_DISABLE_EXTERNAL_EDITOR)")

	f.String("mongosh-bin", "", "MongoDB Shell executable for mongosh tools; default: mongosh on PATH (JOBRUNR_MONGOSH_BIN)")

	// A flag overrides everything else only when it was actually set.
	for flag, key := range map[string]string{
		"brand": config.KeyBrand, "port": config.KeyPort,
		"workers": config.KeyWorkers, "retention-days": config.KeyRetentionDays,
		"disable-external-editor": config.KeyDisableExternalEditor, "mongosh-bin": config.KeyMongoshBin,
	} {
		if err := viper.BindPFlag(key, f.Lookup(flag)); err != nil {
			panic(err)
		}
	}
}
