// Command chat is a small terminal client for the assistant. It renders proposed actions as a
// y/n prompt, and only a "y" sends the structured confirmation.
//
//	go run ./cmd/chat -as sarah
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/google/uuid"

	"github.com/cn505240/ascend/internal/seed"
)

var people = map[string]uuid.UUID{
	"sarah": seed.Sarah, "bob": seed.Bob, "mia": seed.Mia, "frank": seed.Frank, "fiona": seed.Fiona,
	"femi": seed.Femi, "leo": seed.Leo, "vera": seed.Vera, "ada": seed.Ada,
}

type chatResponse struct {
	ConversationID string `json:"conversation_id"`
	Reply          string `json:"reply"`
	PendingAction  *struct {
		ID      string          `json:"id"`
		Tool    string          `json:"tool"`
		Summary string          `json:"summary"`
		Preview json.RawMessage `json:"preview"`
	} `json:"pending_action"`
	ToolCalls []struct{ Name, Status string } `json:"tool_calls"`
	// Problem fields.
	Type   string `json:"type"`
	Detail string `json:"detail"`
}

func main() {
	as := flag.String("as", "sarah", "seeded user to chat as: "+strings.Join(names(), ", "))
	base := flag.String("url", "http://localhost:8080", "API base URL")
	flag.Parse()
	if err := run(*base, strings.ToLower(*as)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func names() []string {
	out := make([]string, 0, len(people))
	for n := range people {
		out = append(out, n)
	}
	return out
}

func run(base, who string) error {
	id, ok := people[who]
	if !ok {
		return fmt.Errorf("unknown user %q", who)
	}
	var tok struct{ Token string }
	if err := post(base, "", "/dev/token", map[string]any{"user_id": id}, &tok); err != nil || tok.Token == "" {
		return fmt.Errorf("getting a token (is the API running with DEV_ENDPOINTS=true?): %v", err)
	}
	fmt.Printf("Chatting as %s. Ctrl-D to quit.\n\n", who)
	in := bufio.NewScanner(os.Stdin)
	var conv string
	for {
		fmt.Print("you> ")
		if !in.Scan() {
			fmt.Println()
			return nil
		}
		msg := strings.TrimSpace(in.Text())
		if msg == "" {
			continue
		}
		body := map[string]any{"message": msg}
		if conv != "" {
			body["conversation_id"] = conv
		}
		var resp chatResponse
		if err := post(base, tok.Token, "/agent/chat", body, &resp); err != nil {
			return err
		}
		for resp.Type == "" {
			conv = resp.ConversationID
			for _, c := range resp.ToolCalls {
				fmt.Printf("  · %s (%s)\n", c.Name, c.Status)
			}
			fmt.Printf("assistant> %s\n\n", resp.Reply)
			if resp.PendingAction == nil {
				break
			}
			fmt.Printf("  ┌ Proposed: %s\n", resp.PendingAction.Summary)
			fmt.Print("  └ Confirm? [y/N] ")
			if !in.Scan() || strings.ToLower(strings.TrimSpace(in.Text())) != "y" {
				fmt.Println("  Not confirmed. Say what you'd like instead.")
				fmt.Println()
				break
			}
			actionID := resp.PendingAction.ID
			resp = chatResponse{}
			if err := post(base, tok.Token, "/agent/chat", map[string]any{"conversation_id": conv,
				"confirm_action_id": actionID}, &resp); err != nil {
				return err
			}
		}
		if resp.Type != "" {
			fmt.Printf("error> %s: %s\n\n", resp.Type, resp.Detail)
		}
	}
}

func post(base, token, path string, body any, out any) error {
	b, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPost, base+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}
