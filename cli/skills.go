package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

var skillCmd = &cobra.Command{
	Use:   "skill",
	Short: "Manage ClawOS skills",
}

// ── clawos skill list ──────────────────────────────────────────────────────

var skillListCmd = &cobra.Command{
	Use:   "list",
	Short: "List installed skills from the control plane",
	RunE: func(cmd *cobra.Command, args []string) error {
		cpURL, _ := cmd.Flags().GetString("controlplane")
		resp, err := http.Get(cpURL + "/api/skills")
		if err != nil {
			return fmt.Errorf("control plane unreachable at %s: %w", cpURL, err)
		}
		defer resp.Body.Close()

		var skills []struct {
			Metadata struct {
				ID      string `json:"id"`
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"metadata"`
			Spec struct {
				Sandbox struct {
					AppArmor string `json:"apparmor"`
				} `json:"sandbox"`
			} `json:"spec"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&skills); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}

		if len(skills) == 0 {
			fmt.Println("No skills installed.")
			fmt.Println("Skills are installed via Nix: add the skill package to services.clawos-skill-manager.installedSkills")
			return nil
		}

		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tNAME\tVERSION\tAPPARMOR")
		for _, s := range skills {
			fmt.Fprintf(w, "%s\t%s\tv%s\t%s\n",
				s.Metadata.ID, s.Metadata.Name, s.Metadata.Version,
				s.Spec.Sandbox.AppArmor)
		}
		return w.Flush()
	},
}

// ── clawos skill show ──────────────────────────────────────────────────────

var skillShowCmd = &cobra.Command{
	Use:   "show <skill-id>",
	Short: "Show details for a skill",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cpURL, _ := cmd.Flags().GetString("controlplane")
		resp, err := http.Get(cpURL + "/api/skills/" + args[0])
		if err != nil {
			return fmt.Errorf("control plane unreachable: %w", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode == http.StatusNotFound {
			return fmt.Errorf("skill %q not found", args[0])
		}

		var manifest interface{}
		_ = json.NewDecoder(resp.Body).Decode(&manifest)
		out, _ := json.MarshalIndent(manifest, "", "  ")
		fmt.Println(string(out))
		return nil
	},
}

func init() {
	skillCmd.PersistentFlags().String("controlplane", "http://localhost:8080", "Control plane URL")
	skillCmd.AddCommand(skillListCmd, skillShowCmd)
}
