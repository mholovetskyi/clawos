package main

import (
	"fmt"
	"log"
	"net/url"
	"os"
	"os/signal"

	"github.com/gorilla/websocket"
	"github.com/spf13/cobra"
)

var logsCmd = &cobra.Command{
	Use:   "logs <name>",
	Short: "Stream live events from an agent's gateway",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		name := args[0]

		client := NewLauncherClient(launcherURL)
		rec, err := client.GetAgent(name)
		if err != nil {
			return err
		}

		if rec.Status != "running" {
			return fmt.Errorf("agent %q is not running (status: %s)", name, rec.Status)
		}

		wsURL := url.URL{
			Scheme: "ws",
			Host:   fmt.Sprintf("%s:18789", rec.GatewayIP),
			Path:   "/ws",
		}

		fmt.Printf("Connecting to agent %q gateway at %s...\n", name, wsURL.String())
		fmt.Printf("Press Ctrl+C to disconnect.\n\n")

		conn, _, err := websocket.DefaultDialer.Dial(wsURL.String(), nil)
		if err != nil {
			return fmt.Errorf("WebSocket connect failed: %w\n"+
				"Hint: verify gateway is running at http://%s:18789/health", err, rec.GatewayIP)
		}
		defer conn.Close()

		// Handle Ctrl+C
		interrupt := make(chan os.Signal, 1)
		signal.Notify(interrupt, os.Interrupt)

		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				_, msg, err := conn.ReadMessage()
				if err != nil {
					if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway) {
						log.Printf("connection closed: %v", err)
					}
					return
				}
				fmt.Printf("%s\n", msg)
			}
		}()

		select {
		case <-done:
			fmt.Println("\nConnection closed.")
		case <-interrupt:
			fmt.Println("\nDisconnecting...")
			_ = conn.WriteMessage(websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
		}
		return nil
	},
}
