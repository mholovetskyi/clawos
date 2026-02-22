package main

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/spf13/cobra"
)

var identityCmd = &cobra.Command{
	Use:   "identity",
	Short: "Inspect ClawOS agent and user identities",
}

// ── clawos identity whoami ─────────────────────────────────────────────────

var identityWhoamiCmd = &cobra.Command{
	Use:   "whoami",
	Short: "Show the identity service public signing key",
	RunE: func(cmd *cobra.Command, args []string) error {
		idURL, _ := cmd.Flags().GetString("identity")
		resp, err := http.Get(idURL + "/public-key")
		if err != nil {
			return fmt.Errorf("identity service unreachable at %s: %w", idURL, err)
		}
		defer resp.Body.Close()

		var result map[string]string
		if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}

		fmt.Printf("Algorithm:  %s\n", result["algorithm"])
		fmt.Printf("Public key: %s\n", result["public_key"])
		return nil
	},
}

// ── clawos identity token <agent> ──────────────────────────────────────────

var identityTokenCmd = &cobra.Command{
	Use:   "token <agent-name>",
	Short: "Issue (or re-issue) an Ed25519 identity token for an agent",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		idURL, _ := cmd.Flags().GetString("identity")
		agentName := args[0]

		req, _ := http.NewRequest(http.MethodPost, idURL+"/agents/"+agentName+"/identity", nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return fmt.Errorf("identity service unreachable: %w", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode >= 400 {
			return fmt.Errorf("identity service returned %d", resp.StatusCode)
		}

		var result map[string]string
		if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}

		fmt.Printf("Agent:      %s\n", result["agent"])
		fmt.Printf("Public key: %s\n", result["public_key"])
		fmt.Printf("Token:\n%s\n", result["token"])
		return nil
	},
}

// ── clawos identity get <agent> ────────────────────────────────────────────

var identityGetCmd = &cobra.Command{
	Use:   "get <agent-name>",
	Short: "Get the public key for an existing agent identity",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		idURL, _ := cmd.Flags().GetString("identity")
		resp, err := http.Get(idURL + "/agents/" + args[0] + "/identity")
		if err != nil {
			return fmt.Errorf("identity service unreachable: %w", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode == http.StatusNotFound {
			return fmt.Errorf("no identity found for agent %q", args[0])
		}

		var result map[string]string
		_ = json.NewDecoder(resp.Body).Decode(&result)
		fmt.Printf("Public key: %s\n", result["public_key"])
		return nil
	},
}

func init() {
	identityCmd.PersistentFlags().String("identity", "http://localhost:2082", "Identity manager URL")
	identityCmd.AddCommand(identityWhoamiCmd, identityTokenCmd, identityGetCmd)
}
