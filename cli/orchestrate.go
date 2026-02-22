package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

var groupCmd = &cobra.Command{
	Use:   "group",
	Short: "Manage agent groups and multi-agent workflows",
}

// ── clawos group create ────────────────────────────────────────────────────

var groupCreateCmd = &cobra.Command{
	Use:   "create --name <name> --leader <agent>",
	Short: "Create a new agent group",
	RunE: func(cmd *cobra.Command, args []string) error {
		orchURL, _ := cmd.Flags().GetString("orchestrator")
		name, _ := cmd.Flags().GetString("name")
		leader, _ := cmd.Flags().GetString("leader")
		if name == "" || leader == "" {
			return fmt.Errorf("--name and --leader are required")
		}

		body, _ := json.Marshal(map[string]string{"name": name, "leader": leader})
		resp, err := http.Post(orchURL+"/groups", "application/json", bytes.NewReader(body))
		if err != nil {
			return fmt.Errorf("orchestrator unreachable at %s: %w", orchURL, err)
		}
		defer resp.Body.Close()

		var group map[string]interface{}
		_ = json.NewDecoder(resp.Body).Decode(&group)
		fmt.Printf("Group created: %v (id: %v)\n", group["name"], group["id"])
		return nil
	},
}

// ── clawos group list ──────────────────────────────────────────────────────

var groupListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all agent groups",
	RunE: func(cmd *cobra.Command, args []string) error {
		orchURL, _ := cmd.Flags().GetString("orchestrator")
		resp, err := http.Get(orchURL + "/groups")
		if err != nil {
			return fmt.Errorf("orchestrator unreachable: %w", err)
		}
		defer resp.Body.Close()

		var groups []struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Leader  string `json:"leader"`
			Members []struct {
				AgentName string `json:"agent_name"`
				Role      string `json:"role"`
			} `json:"members"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&groups); err != nil {
			return fmt.Errorf("decode: %w", err)
		}

		if len(groups) == 0 {
			fmt.Println("No groups. Use `clawos group create` to start one.")
			return nil
		}

		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tNAME\tLEADER\tMEMBERS")
		for _, g := range groups {
			fmt.Fprintf(w, "%s\t%s\t%s\t%d\n", g.ID, g.Name, g.Leader, len(g.Members))
		}
		return w.Flush()
	},
}

// ── clawos group add ───────────────────────────────────────────────────────

var groupAddCmd = &cobra.Command{
	Use:   "add --group <id> --agent <name> --role <role> --gateway <url>",
	Short: "Add an agent to a group",
	RunE: func(cmd *cobra.Command, args []string) error {
		orchURL, _ := cmd.Flags().GetString("orchestrator")
		groupID, _ := cmd.Flags().GetString("group")
		agent, _ := cmd.Flags().GetString("agent")
		role, _ := cmd.Flags().GetString("role")
		gateway, _ := cmd.Flags().GetString("gateway")

		if groupID == "" || agent == "" {
			return fmt.Errorf("--group and --agent are required")
		}
		if gateway == "" {
			gateway = fmt.Sprintf("http://10.0.0.2:18789") // sensible default
		}

		body, _ := json.Marshal(map[string]string{
			"agent_name":  agent,
			"role":        role,
			"gateway_url": gateway,
		})
		resp, err := http.Post(orchURL+"/groups/"+groupID+"/members",
			"application/json", bytes.NewReader(body))
		if err != nil {
			return fmt.Errorf("orchestrator unreachable: %w", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode >= 400 {
			return fmt.Errorf("orchestrator returned %d", resp.StatusCode)
		}
		fmt.Printf("Added agent %q to group %q as %q\n", agent, groupID, role)
		return nil
	},
}

// ── clawos group run-workflow ──────────────────────────────────────────────

var groupRunWorkflowCmd = &cobra.Command{
	Use:   "run-workflow --group <id> --kind <sequential|parallel|fan-out>",
	Short: "Start a workflow across a group of agents",
	Example: `  # Run a parallel workflow across a group (steps in JSON file)
  clawos group run-workflow --group <id> --kind parallel --steps steps.json`,
	RunE: func(cmd *cobra.Command, args []string) error {
		orchURL, _ := cmd.Flags().GetString("orchestrator")
		groupID, _ := cmd.Flags().GetString("group")
		kind, _ := cmd.Flags().GetString("kind")
		stepsFile, _ := cmd.Flags().GetString("steps")

		if groupID == "" {
			return fmt.Errorf("--group is required")
		}

		var steps json.RawMessage = json.RawMessage(`[]`)
		if stepsFile != "" {
			data, err := os.ReadFile(stepsFile)
			if err != nil {
				return fmt.Errorf("read steps file: %w", err)
			}
			steps = data
		}

		body, _ := json.Marshal(map[string]interface{}{
			"group_id": groupID,
			"kind":     kind,
			"steps":    steps,
		})
		resp, err := http.Post(orchURL+"/workflows", "application/json", bytes.NewReader(body))
		if err != nil {
			return fmt.Errorf("orchestrator unreachable: %w", err)
		}
		defer resp.Body.Close()

		var workflow map[string]interface{}
		_ = json.NewDecoder(resp.Body).Decode(&workflow)

		if resp.StatusCode >= 400 {
			return fmt.Errorf("workflow creation failed: %v", workflow)
		}

		fmt.Printf("Workflow started: id=%v status=%v\n", workflow["id"], workflow["status"])
		fmt.Printf("Poll status: clawos group workflow-status --id %v\n", workflow["id"])
		return nil
	},
}

// ── clawos group workflow-status ──────────────────────────────────────────

var groupWorkflowStatusCmd = &cobra.Command{
	Use:   "workflow-status --id <workflow-id>",
	Short: "Check the status of a running workflow",
	RunE: func(cmd *cobra.Command, args []string) error {
		orchURL, _ := cmd.Flags().GetString("orchestrator")
		id, _ := cmd.Flags().GetString("id")
		if id == "" {
			return fmt.Errorf("--id is required")
		}
		resp, err := http.Get(orchURL + "/workflows/" + id)
		if err != nil {
			return fmt.Errorf("orchestrator unreachable: %w", err)
		}
		defer resp.Body.Close()

		var wf interface{}
		_ = json.NewDecoder(resp.Body).Decode(&wf)
		out, _ := json.MarshalIndent(wf, "", "  ")
		fmt.Println(string(out))
		return nil
	},
}

func init() {
	groupCmd.PersistentFlags().String("orchestrator", "http://localhost:2081", "Orchestrator URL")

	groupCreateCmd.Flags().String("name", "", "Group name")
	groupCreateCmd.Flags().String("leader", "", "Leader agent name")

	groupAddCmd.Flags().String("group", "", "Group ID")
	groupAddCmd.Flags().String("agent", "", "Agent name to add")
	groupAddCmd.Flags().String("role", "worker", "Member role (leader/worker/observer)")
	groupAddCmd.Flags().String("gateway", "", "Agent gateway URL (http://10.0.0.X:18789)")

	groupRunWorkflowCmd.Flags().String("group", "", "Group ID")
	groupRunWorkflowCmd.Flags().String("kind", "sequential", "Workflow kind: sequential|parallel|fan-out")
	groupRunWorkflowCmd.Flags().String("steps", "", "Path to steps JSON file")

	groupWorkflowStatusCmd.Flags().String("id", "", "Workflow ID")

	groupCmd.AddCommand(groupCreateCmd, groupListCmd, groupAddCmd,
		groupRunWorkflowCmd, groupWorkflowStatusCmd)
}
