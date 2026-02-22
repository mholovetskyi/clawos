package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

var launcherURL string

var rootCmd = &cobra.Command{
	Use:   "clawos",
	Short: "ClawOS — AI agent lifecycle management",
	Long: `ClawOS manages autonomous AI agents running in Firecracker microVMs.

Each agent runs an isolated OpenClaw gateway with its own filesystem,
network, and workspace. Use the commands below to spawn, inspect, and
control agents.`,
}

func init() {
	rootCmd.PersistentFlags().StringVar(
		&launcherURL,
		"launcher",
		"http://localhost:2080",
		"URL of the vm-launcher daemon",
	)
	rootCmd.AddCommand(agentCmd, logsCmd, statusCmd,
		// Phase 2
		skillCmd, identityCmd, groupCmd,
	)
}

func main() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
