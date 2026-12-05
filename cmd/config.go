package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"nexussds.com/jobrunr/app/config"
)

var configCmd = &cobra.Command{
	Use:   "config",
	Short: "Print the effective configuration",
	Run: func(cmd *cobra.Command, _ []string) {
		out := cmd.OutOrStdout()
		fmt.Fprintf(out, "brand:          %s\n", config.Brand())
		fmt.Fprintf(out, "port:           %s\n", config.Port())
		fmt.Fprintf(out, "workers:        %d\n", config.Workers())
		fmt.Fprintf(out, "retention_days: %d\n", int(config.RetentionPeriod().Hours()/24))
	},
}

func init() { rootCmd.AddCommand(configCmd) }
