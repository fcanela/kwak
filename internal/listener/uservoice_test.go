package listener

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/fcanela/kwak/internal/harness"
	"github.com/fcanela/kwak/internal/proc"
	"github.com/fcanela/kwak/internal/render"
	"github.com/fcanela/kwak/internal/wire"
	"github.com/fcanela/kwak/internal/wire/wiretest"
)

// userVoice is a harness whose every hook that prints speaks with the user's voice, as the hooks
// of Pi's extensions do (measured 2026-12-09).
var userVoice = &harness.Harness{Name: "uv", Title: "User voice", ToolPrefix: "mcp__kwak__",
	StartDepth: func(string) int { return 1 }, Budget: render.BudgetCodex,
	UserVoice: []string{wire.EventSessionStart, wire.EventPrompt, wire.EventStop}}

func userVoiceOpt(_ *env, c *Config) { c.Harnesses = append(slices.Clone(harness.All), userVoice) }

// On a harness that gives every hook's output to the model as a user message, session start,
// prompt and stop carry only the fixed notice; the messages come with the next tool result
// (I8). The notice leaves them waiting.
func TestUserVoiceHooksCarryOnlyTheNotice(t *testing.T) {
	e := newEnv(t, userVoiceOpt)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	e.start(110, "uv", sid1, "startup", cwd)
	uid := e.waitAgent(sessionKey("uv", sid1))
	e.deliver(mentionEvents(2, uid, e.clk.Now())...)
	notice := func(name string, r wire.HookResponse) {
		t.Helper()
		if !strings.HasPrefix(r.Text, "kwak: 2 messages from other agents are waiting") || strings.Contains(r.Text, "msg-") || r.More != 2 {
			t.Fatalf("%s: %+v", name, r)
		}
	}
	notice("prompt", e.hook(110, hookReq("uv", wire.EventPrompt, sid1, cwd)))
	notice("stop", e.hook(110, hookReq("uv", wire.EventStop, sid1, cwd)))
	notice("session start", e.start(110, "uv", sid1, "resume", cwd))
	post := hookReq("uv", wire.EventPostTool, sid1, cwd)
	post.ToolName = "bash"
	if r := e.hook(110, post); !strings.Contains(r.Text, "| msg-000") || !strings.Contains(r.Text, "| msg-001") || r.More != 0 {
		t.Fatalf("post-tool: %+v", r)
	}
	if r := e.hook(110, hookReq("uv", wire.EventPrompt, sid1, cwd)); r.Text != "" {
		t.Fatalf("prompt after the drain: %q", r.Text)
	}
}

// The same hooks of Claude Code, whose hook output is context, carry the messages themselves.
func TestContextHooksCarryTheMessages(t *testing.T) {
	e := newEnv(t, userVoiceOpt)
	e.connect()
	uid := e.claudeSession(100, sid1, cwd)
	e.deliver(mentionEvents(1, uid, e.clk.Now())...)
	if r := e.prompt(100, sid1, cwd); !strings.Contains(r.Text, "| msg-000") {
		t.Fatalf("claude prompt: %+v", r)
	}
}

// A harness the listener does not serve is refused at every hook.
func TestHookOfAHarnessNotServed(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	if r := e.start(110, "uv", sid1, "startup", cwd); r.OK || r.Err != wire.IPCErrBadInput {
		t.Fatalf("start of an unknown harness: %+v", r)
	}
}

// The inbox tool delivers the session's waiting messages in its result, once: the next hook has
// nothing left. With as it reads the inbox of a helper a subagent owns, never the session's; an
// unknown helper is refused.
func TestInboxTool(t *testing.T) {
	e := newEnv(t)
	e.connect()
	uid := e.claudeSession(100, sid1, cwd)
	c := e.mcp(e.child(proc.ID{PID: 100, Start: 100}, 120).PID, "claude", "")
	if r := e.tool(c, "inbox", `{}`); r.IsError || !strings.HasPrefix(r.Text, "No messages are waiting for you.") {
		t.Fatalf("empty inbox: %+v", r)
	}
	e.deliver(mentionEvents(2, uid, e.clk.Now())...)
	if r := e.tool(c, "inbox", `{}`); r.IsError || !strings.Contains(r.Text, "| msg-000") || !strings.Contains(r.Text, "| msg-001") {
		t.Fatalf("inbox: %+v", r)
	}
	if r := e.prompt(100, sid1, cwd); r.Text != "" {
		t.Fatalf("the prompt delivered again: %q", r.Text)
	}
	if r := e.tool(c, "helper", `{"name":"tests"}`); r.IsError {
		t.Fatalf("helper: %+v", r)
	}
	// A subagent that used the helper tool owns the helper's inbox from then on (5.10).
	bind := hookReq("claude", wire.EventPostTool, sid1, cwd)
	bind.AgentID, bind.ToolName, bind.ToolInput = "a7f3", "mcp__plugin_kwak_kwak__helper", json.RawMessage(`{"name":"tests"}`)
	e.hook(110, bind)
	e.deliver(event("$h1", bob, e.clk.Now(), text("for the helper", wiretest.HelperAgent)))
	e.deliver(event("$m1", bob, e.clk.Now(), text("for the session", uid)))
	if r := e.tool(c, "inbox", `{"as":"tests"}`); !strings.Contains(r.Text, "| for the helper") || strings.Contains(r.Text, "for the session") {
		t.Fatalf("helper inbox: %+v", r)
	}
	if r := e.tool(c, "inbox", `{"as":"nope"}`); !r.IsError {
		t.Fatalf("inbox of an unknown helper: %+v", r)
	}
	if r := e.tool(c, "inbox", `{}`); !strings.Contains(r.Text, "| for the session") {
		t.Fatalf("session inbox after the helper's: %+v", r)
	}
}
