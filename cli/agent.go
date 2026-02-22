package main

import (
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

var agentCmd = &cobra.Command{
	Use:   "agent",
	Short: "Manage ClawOS agents",
}

// ── clawos agent spawn ─────────────────────────────────────────────────────

var (
	spawnModel     string
	spawnMemMB     int
	spawnVCPUs     int
	spawnAPIKey    string
	spawnGroupName string
)

var spawnCmd = &cobra.Command{
	Use:   "spawn --name <name> --model <model>",
	Short: "Spawn a new agent in a Firecracker microVM",
	Example: `  clawos agent spawn --name work --model claude-haiku-4-5-20251001
  clawos agent spawn --name research --model claude-sonnet-4-6 --mem 1024`,
	RunE: func(cmd *cobra.Command, args []string) error {
		name, _ := cmd.Flags().GetString("name")
		if name == "" {
			return fmt.Errorf("--name is required")
		}

		apiKey := spawnAPIKey
		if apiKey == "" {
			apiKey = os.Getenv("ANTHROPIC_API_KEY")
		}
		if apiKey == "" {
			return fmt.Errorf("API key required: set --api-key or ANTHROPIC_API_KEY env var")
		}

		client := NewLauncherClient(launcherURL)
		if err := client.Health(); err != nil {
			return err
		}

		fmt.Printf("Spawning agent %q (model: %s, mem: %dMB, vcpus: %d)...\n",
			name, spawnModel, spawnMemMB, spawnVCPUs)

		rec, err := client.SpawnAgent(LaunchRequest{
			Name:      name,
			Model:     spawnModel,
			MemMB:     spawnMemMB,
			VCPUs:     spawnVCPUs,
			APIKey:    apiKey,
			GroupName: spawnGroupName,
		})
		if err != nil {
			return fmt.Errorf("spawn failed: %w", err)
		}

		fmt.Printf("\nAgent spawned successfully!\n")
		fmt.Printf("  Name:       %s\n", rec.Name)
		fmt.Printf("  Status:     %s\n", rec.Status)
		fmt.Printf("  Gateway:    http://%s:18789\n", rec.GatewayIP)
		fmt.Printf("  ID:         %s\n", rec.ID)
		fmt.Printf("\nConnect:  clawos logs %s\n", rec.Name)
		return nil
	},
}

// ── clawos agent list ──────────────────────────────────────────────────────

var listCmd = &cobra.Command{
	Use:   "list",
	Short: "List all agents",
	RunE: func(cmd *cobra.Command, args []string) error {
		client := NewLauncherClient(launcherURL)
		records, err := client.ListAgents()
		if err != nil {
			return err
		}

		if len(records) == 0 {
			fmt.Println("No agents running. Use `clawos agent spawn` to start one.")
			return nil
		}

		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "NAME\tSTATUS\tGATEWAY\tMODEL\tCREATED")
		for _, rec := range records {
			age := time.Since(rec.CreatedAt).Round(time.Second)
			fmt.Fprintf(w, "%s\t%s\thttp://%s:18789\t%s\t%s ago\n",
				rec.Name, rec.Status, rec.GatewayIP, rec.Model, age)
		}
		return w.Flush()
	},
}

// ── clawos agent stop ──────────────────────────────────────────────────────

var stopCmd = &cobra.Command{
	Use:   "stop <name>",
	Short: "Stop an agent and destroy its microVM",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		name := args[0]
		client := NewLauncherClient(launcherURL)
		fmt.Printf("Stopping agent %q...\n", name)
		if err := client.StopAgent(name); err != nil {
			return err
		}
		fmt.Printf("Agent %q stopped.\n", name)
		return nil
	},
}

func init() {
	spawnCmd.Flags().StringP("name", "n", "", "Agent name (required)")
	spawnCmd.Flags().StringVar(&spawnModel, "model", "claude-haiku-4-5-20251001", "AI model ID")
	spawnCmd.Flags().IntVar(&spawnMemMB, "mem", 512, "Memory in MB")
	spawnCmd.Flags().IntVar(&spawnVCPUs, "vcpu", 1, "Virtual CPUs")
	spawnCmd.Flags().StringVar(&spawnAPIKey, "api-key", "", "AI provider API key (or use ANTHROPIC_API_KEY env)")
	spawnCmd.Flags().StringVar(&spawnGroupName, "group", "", "Add agent to this group on spawn (Phase 2)")

	agentCmd.AddCommand(spawnCmd, listCmd, stopCmd)
}
