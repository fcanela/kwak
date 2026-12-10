//go:build integration && linux

package e2e

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fcanela/kwak/internal/render"
	"github.com/fcanela/kwak/internal/wire"
)

// TestPi runs a Pi session through the real kwak binaries and a real listener: the hook is a
// direct child of the fake pi (no shell), session-start binds it, the MCP server resolves it by
// ancestry, and a mention reaches it as a fixed notice at the prompt and at Stop and as the full
// text at the next post-tool (spec 6.5).
func TestPi(t *testing.T) {
	w := Start(t)
	if w == nil {
		return
	}
	p := w.Bob.NewHarness(t, wire.HarnessPi)
	p.Begin(t)
	pID := AgentID("bob", wire.HarnessPi, p.SessionID)
	if got := w.Bob.WaitAgent(t, p); got != pID {
		t.Fatalf("pi's agent is %s, want %s", got, pID)
	}
	w.WaitMember(t, pID, true)
	if got := p.ToolName(wire.ToolSend); got != "mcp__kwak__send" {
		t.Fatalf("tool name %q", got)
	}

	if _, err := w.Alice.Human.C.Join(t.Context(), w.Room); err != nil {
		t.Fatalf("alice joins the agents room: %v", err)
	}
	// Pi sends through the MCP tool, resolved by ancestry, and another participant sees it from
	// the Pi agent.
	sent := p.MustCall(t, wire.ToolSend, map[string]any{"text": "Pi: hello from Pi"})
	if !strings.HasPrefix(sent, "Sent as "+Short(pID)+" in thread ") {
		t.Fatalf("send: %q", sent)
	}
	got, err := w.Alice.Human.C.Event(t.Context(), w.Room, ThreadOf(t, sent))
	if err != nil {
		t.Fatalf("alice reads pi's message: %v", err)
	}
	var body struct {
		Body string `json:"body"`
	}
	json.Unmarshal(got.Content, &body)
	if got.Sender != pID || !strings.Contains(body.Body, "Pi: hello from Pi") {
		t.Fatalf("alice sees %q from %s, want it from %s", body.Body, got.Sender, pID)
	}
	ev := SendContent(t, w.Alice.Human.C, w.Room, map[string]any{"msgtype": "m.text", "body": "Pi: are you there?",
		"m.mentions": map[string]any{"user_ids": []string{pID}}})
	w.Bob.WaitInbox(t, p, 1)
	it := w.Item(t, ev, render.Mention, "")
	// Pi's extension injects user-role messages at a prompt and at Stop, so those carry only the
	// fixed notice; the text comes with the tool result (DV-25).
	notice := ContextJSON("UserPromptSubmit", PiNotice(1))
	SameJSON(t, "pi prompt", p.Hook(t, wire.EventPrompt, nil), notice)
	if out := p.Hook(t, wire.EventStop, map[string]any{"stop_hook_active": true}); len(out) != 0 {
		t.Fatalf("stop with stop_hook_active printed %q", out)
	}
	SameJSON(t, "pi stop", p.Hook(t, wire.EventStop, nil), ContextJSON("Stop", PiNotice(1)))
	SameJSON(t, "pi post-tool", p.Hook(t, wire.EventPostTool, nil), ContextJSON("PostToolUse", Rendered(pID, wire.HarnessPi, it)))
	if out := p.Hook(t, wire.EventPrompt, nil); len(out) != 0 {
		t.Fatalf("prompt after the drain printed %q", out)
	}
}
