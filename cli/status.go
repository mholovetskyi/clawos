package main

import (
	"fmt"
	"net/http"
	"time"

	"github.com/spf13/cobra"
)

var statusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show ClawOS system status",
	RunE: func(cmd *cobra.Command, args []string) error {
		client := NewLauncherClient(launcherURL)

		// vm-launcher health
		launcherOK := true
		if err := client.Health(); err != nil {
			launcherOK = false
			fmt.Printf("vm-launcher:  OFFLINE (%s)\n", launcherURL)
		} else {
			fmt.Printf("vm-launcher:  OK      (%s)\n", launcherURL)
		}

		if !launcherOK {
			return nil
		}

		// Agent VMs
		records, err := client.ListAgents()
		if err != nil {
			return fmt.Errorf("could not list agents: %w", err)
		}

		fmt.Printf("Agents:       %d total\n\n", len(records))

		if len(records) == 0 {
			fmt.Println("No agents. Use `clawos agent spawn` to start one.")
			return nil
		}

		httpClient := &http.Client{Timeout: 2 * time.Second}
		for _, rec := range records {
			gwURL := fmt.Sprintf("http://%s:18789/health", rec.GatewayIP)
			gwStatus := "UNREACHABLE"
			if resp, err := httpClient.Get(gwURL); err == nil {
				resp.Body.Close()
				if resp.StatusCode < 500 {
					gwStatus = "OK"
				}
			}
			fmt.Printf("  %-20s  %-10s  gateway %-15s  %s\n",
				rec.Name, rec.Status, rec.GatewayIP+":18789", gwStatus)
		}
		return nil
	},
}
