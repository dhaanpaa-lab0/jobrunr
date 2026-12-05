package cmd

import (
	"fmt"
	"path/filepath"

	"github.com/spf13/cobra"

	"nexussds.com/jobrunr/app/persistence"
	"nexussds.com/jobrunr/app/queue"
)

var authCmd = &cobra.Command{
	Use:   "auth",
	Short: "Authentication maintenance",
}

var authResetCmd = &cobra.Command{
	Use:   "reset",
	Short: "Turn authentication off and end all sessions (recovery if you are locked out)",
	Long: `Removes the stored authentication settings and sessions, so the server starts
with no authentication. Stop the server first. Afterwards sign in to the UI,
open Authentication, and configure it again.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		dbPath := filepath.Join(persistence.SpecialFolders["data"], "jobrunr.db")
		if err := queue.ResetAuth(dbPath); err != nil {
			return fmt.Errorf("could not reset authentication in %s (is the server still running?): %w", dbPath, err)
		}
		fmt.Println("Authentication is now off. Start the server and configure it under Authentication.")
		return nil
	},
}

func init() {
	authCmd.AddCommand(authResetCmd)
	rootCmd.AddCommand(authCmd)
}
