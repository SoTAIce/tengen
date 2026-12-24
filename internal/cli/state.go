package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"tengen/internal/server"
)

// cmdState is run by Antigravity CLI whenever its state changes. It reads what
// that is, passes on the id of the conversation and what it has used, and prints a window title, in
// the form that Tengen reads states from if nothing better arrives.
func cmdState(c *client, _ []string) error {
	var in struct {
		ConversationID string          `json:"conversation_id"`
		State          string          `json:"agent_state"`
		Usage          server.AgyUsage `json:"context_window"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil {
		return err
	}
	icon := map[string]string{"working": "✦", "tool_use": "✦", "reviewing": "✦", "idle": "◇", "authenticating": "✋"}[in.State]
	fmt.Println(icon, "Antigravity")
	if in.ConversationID == "" {
		return nil
	}
	return c.call("POST", "/api/terminals/"+os.Getenv("TENGEN_TERMINAL_ID")+"/session", map[string]any{"id": in.ConversationID, "usage": in.Usage}, nil)
}
