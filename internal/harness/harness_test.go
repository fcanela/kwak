package harness

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/fcanela/kwak/internal/proc"
	"github.com/fcanela/kwak/internal/wire"
)

// Every harness kwak supports fills the fields the core reads without a nil check.
func TestEveryHarnessIsComplete(t *testing.T) {
	seen := map[wire.Harness]bool{}
	for _, h := range All {
		if !wire.ValidHarness(h.Name) {
			t.Errorf("%q is not a valid harness name", h.Name)
		}
		if seen[h.Name] {
			t.Errorf("%q is listed twice", h.Name)
		}
		seen[h.Name] = true
		for _, ev := range h.UserVoice {
			if !wire.ValidEvent(ev) || ev == wire.EventPostTool {
				t.Errorf("%q speaks as the user at %q", h.Name, ev)
			}
		}
		if h.ToolPrefix == "" || h.StartDepth == nil || h.Output == nil || h.Reopen == nil || h.Budget <= 0 {
			t.Errorf("%q misses a required field: %+v", h.Name, h)
		}
		for _, goos := range []string{"linux", "darwin", "windows"} {
			if n := h.StartDepth(goos); n < 1 {
				t.Errorf("%q start depth %d on %s", h.Name, n, goos)
			}
		}
		for _, tool := range wire.Tools {
			if got, ok := h.Tool(h.ToolPrefix + tool); !ok || got != tool {
				t.Errorf("%q tool %s does not round-trip", h.Name, tool)
			}
		}
		if got, ok := Lookup(h.Name); !ok || got != h {
			t.Errorf("Lookup(%q) = %v, %v", h.Name, got, ok)
		}
	}
	var names []string
	for _, h := range All {
		names = append(names, string(h.Name))
	}
	if !slices.Equal(Names(), names) {
		t.Errorf("Names() = %q, want %q", Names(), names)
	}
}

func TestLookupAndGetOfAnUnknownName(t *testing.T) {
	if _, ok := Lookup("gemini"); ok {
		t.Fatal("unknown harness found")
	}
	g := Get("gemini")
	if g.Name != "gemini" || g.Resume != nil || g.Output != nil || g.Reopen != nil || g.MetaSession || g.Budget <= 0 {
		t.Fatalf("Get of an unknown name %+v", g)
	}
	for _, ev := range []string{wire.EventSessionStart, wire.EventPrompt, wire.EventStop} {
		if !g.SpeaksAsUser(ev) {
			t.Errorf("an unknown harness prints %s as context", ev)
		}
	}
	if g.SpeaksAsUser(wire.EventPostTool) {
		t.Error("an unknown harness has no event left to deliver at")
	}
	if p := g.Probe(chain(5), "linux", true); len(p) != 2 {
		t.Fatalf("probe %v", p)
	}
}

func chain(n int) []proc.ID {
	out := make([]proc.ID, n)
	for i := range out {
		out[i] = proc.ID{PID: 100 + i, Start: 1}
	}
	return out
}

func TestProbe(t *testing.T) {
	cases := []struct {
		h     *Harness
		goos  string
		start bool
		n     int
		want  []int
	}{
		{Claude, "linux", true, 5, []int{101}},
		{Claude, "linux", false, 5, []int{101, 102}},
		{Claude, "windows", true, 5, []int{101}},
		{Codex, "linux", true, 5, []int{101, 102}},
		{Codex, "linux", false, 5, []int{101, 102}},
		{Codex, "windows", true, 5, []int{101, 102, 103}},
		{Codex, "windows", false, 5, []int{101, 102, 103}},
		{Codex, "linux", true, 2, []int{101}},
		{Pi, "linux", true, 5, []int{101}},
		{Pi, "linux", false, 5, []int{101, 102}},
		{Pi, "windows", true, 5, []int{101}},
		{Codex, "linux", true, 1, nil},
		{Claude, "linux", true, 0, nil},
	}
	for _, c := range cases {
		var got []int
		for _, id := range c.h.Probe(chain(c.n), c.goos, c.start) {
			got = append(got, id.PID)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s %s start=%v chain %d: %v, want %v", c.h.Name, c.goos, c.start, c.n, got, c.want)
		}
	}
}

func TestOutput(t *testing.T) {
	cases := []struct {
		h                *Harness
		event, hookEvent string
		want             string
	}{
		{Claude, wire.EventSessionStart, "", `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"<hi>"}}`},
		{Claude, wire.EventPrompt, "", `{"hookSpecificOutput":{"hookEventName":"UserPromptSubmit","additionalContext":"<hi>"}}`},
		{Claude, wire.EventPostTool, "PostToolUse", `{"hookSpecificOutput":{"hookEventName":"PostToolUse","additionalContext":"<hi>"}}`},
		{Claude, wire.EventPostTool, "PostToolUseFailure", `{"hookSpecificOutput":{"hookEventName":"PostToolUseFailure","additionalContext":"<hi>"}}`},
		{Claude, wire.EventStop, "", `{"hookSpecificOutput":{"hookEventName":"Stop","additionalContext":"<hi>"}}`},
		{Claude, wire.EventSessionEnd, "", ``},
		{Claude, wire.EventSubagentStop, "", ``},
		{Codex, wire.EventPostTool, "PostToolUseFailure", `{"hookSpecificOutput":{"hookEventName":"PostToolUse","additionalContext":"<hi>"}}`},
		{Codex, wire.EventStop, "", `{"decision":"block","reason":"<hi>"}`},
		{Codex, wire.EventSessionEnd, "", ``},
		{Pi, wire.EventSessionStart, "", `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"<hi>"}}`},
		{Pi, wire.EventPrompt, "", `{"hookSpecificOutput":{"hookEventName":"UserPromptSubmit","additionalContext":"<hi>"}}`},
		{Pi, wire.EventPostTool, "PostToolUseFailure", `{"hookSpecificOutput":{"hookEventName":"PostToolUse","additionalContext":"<hi>"}}`},
		{Pi, wire.EventStop, "", `{"hookSpecificOutput":{"hookEventName":"Stop","additionalContext":"<hi>"}}`},
		{Pi, wire.EventSessionEnd, "", ``},
	}
	for _, c := range cases {
		got := strings.TrimSuffix(string(c.h.Output(c.event, c.hookEvent, "<hi>")), "\n")
		if got != c.want {
			t.Errorf("%s %s %s: %s, want %s", c.h.Name, c.event, c.hookEvent, got, c.want)
		}
	}
}

func TestSessionKey(t *testing.T) {
	const sid = "4f2a9c1e-7b03-4d5a-8c0d-1e2f3a4b5c6d"
	if got := Claude.SessionKey(sid); got != sid {
		t.Errorf("Claude.SessionKey = %q", got)
	}
	h := &Harness{AgentKey: func(id string) string { return "x" + id }}
	if got := h.SessionKey(sid); got != "x"+sid {
		t.Errorf("custom SessionKey = %q", got)
	}
}

func TestClaudeResume(t *testing.T) {
	const sid = "4f2a9c1e-7b03-4d5a-8c0d-1e2f3a4b5c6d"
	got := Claude.Resume("/opt/bin/claude", sid, "go")
	want := ClaudeResumeArgv("/opt/bin/claude", sid, "go", ClaudeResumeStrictMCP)
	if !slices.Equal(got, want) || got[0] != "/opt/bin/claude" || got[2] != "go" || !slices.Contains(got, sid) {
		t.Fatalf("argv %q", got)
	}
	if Codex.Resume != nil {
		t.Fatal("Codex sessions are not resumed in the background yet (DV-14)")
	}
}

// The hook reports only the folder variables that are set; the listener keeps only absolute,
// clean paths of the harness's own variables; a run gets every folder variable, "" to remove.
func TestFolders(t *testing.T) {
	env := map[string]string{"CODEX_HOME": "/home/u/.codex-work", "CLAUDE_CONFIG_DIR": "/home/u/.claude", "OPENAI_API_KEY": "k"}
	got := Codex.Folders(func(k string) string { return env[k] })
	if !maps.Equal(got, map[string]string{"CODEX_HOME": "/home/u/.codex-work"}) {
		t.Errorf("Folders = %v", got)
	}
	if got := Codex.Folders(func(string) string { return "" }); got != nil {
		t.Errorf("Folders with none set = %v", got)
	}
	kept := Codex.KeepFolders(map[string]string{"CODEX_HOME": "/home/u/.codex-work", "CODEX_SQLITE_HOME": "rel",
		"CLAUDE_CONFIG_DIR": "/home/u/.claude", "PATH": "/evil"})
	if !maps.Equal(kept, map[string]string{"CODEX_HOME": "/home/u/.codex-work"}) {
		t.Errorf("KeepFolders = %v", kept)
	}
	for _, v := range []string{"/home/u/../etc", "/home/u/", "", "~/x"} {
		if k := Claude.KeepFolders(map[string]string{"CLAUDE_CONFIG_DIR": v}); k != nil {
			t.Errorf("KeepFolders kept %q", v)
		}
	}
	if got := Codex.RunEnv(kept); !maps.Equal(got, map[string]string{"CODEX_HOME": "/home/u/.codex-work", "CODEX_SQLITE_HOME": ""}) {
		t.Errorf("RunEnv = %v", got)
	}
	if got := Claude.RunEnv(nil); !maps.Equal(got, map[string]string{"CLAUDE_CONFIG_DIR": ""}) {
		t.Errorf("RunEnv(nil) = %v", got)
	}
}

func TestNamesForPeople(t *testing.T) {
	if Claude.BinaryName() != "claude" || (&Harness{Name: "gemini-cli", Binary: "gemini"}).BinaryName() != "gemini" {
		t.Error("BinaryName")
	}
	if Default.ResumeExeCommand() != "kwak config resume-exe" ||
		Codex.ResumeExeCommand() != "kwak config resume-exe --harness codex" {
		t.Error("ResumeExeCommand")
	}
}

// The default screener command fences the model: no tools, no MCP server, no user settings.
func TestClaudeScreen(t *testing.T) {
	got := Claude.Screen("/opt/it's/claude")
	for _, want := range []string{`'/opt/it'\''s/claude' -p "$prompt"`, `--tools ""`, `--strict-mcp-config`,
		`'{"mcpServers":{}}'`, `--setting-sources project`, `--permission-mode dontAsk`} {
		if !strings.Contains(got, want) {
			t.Errorf("screen command misses %s: %s", want, got)
		}
	}
}

func TestUserVoice(t *testing.T) {
	if Claude.SpeaksAsUser(wire.EventStop) || !Codex.SpeaksAsUser(wire.EventStop) || Codex.SpeaksAsUser(wire.EventPrompt) {
		t.Fatal("Claude speaks as the user nowhere, Codex only at stop (DV-4)")
	}
}

// Pi's extension speaks with the user's voice at session start, at a prompt and at the end of a
// turn, but not in a tool result (measured on Pi 1.9.0). Its session ids are UUIDv7, and kwak does
// not run it in the background yet.
func TestPi(t *testing.T) {
	const sid = "01a260c6-2432-74e9-b543-492e0af9d494"
	if got, ok := Lookup("pi"); !ok || got != Pi {
		t.Fatalf("Lookup(pi) = %v, %v", got, ok)
	}
	for _, ev := range []string{wire.EventSessionStart, wire.EventPrompt, wire.EventStop} {
		if !Pi.SpeaksAsUser(ev) {
			t.Errorf("Pi prints %s as context", ev)
		}
	}
	if Pi.SpeaksAsUser(wire.EventPostTool) {
		t.Error("Pi has no event left to deliver at")
	}
	if got := Pi.Reopen(sid); got != "pi --session "+sid {
		t.Errorf("Reopen = %q", got)
	}
	if Pi.SessionKey(sid) != sid || Pi.MetaSession || Pi.EnvSession != "" {
		t.Error("Pi sessions are found by the process tree and named from their own id")
	}
	if got, ok := Pi.Tool("mcp__kwak__thread"); !ok || got != "thread" {
		t.Errorf("Tool = %q, %v", got, ok)
	}
	env := map[string]string{"PI_CODING_AGENT_DIR": "/home/u/.gentle-shell/agent", "PI_CODING_AGENT_SESSION_DIR": "/home/u/s", "PI_MODEL": "x"}
	if got := Pi.Folders(func(k string) string { return env[k] }); !maps.Equal(got,
		map[string]string{"PI_CODING_AGENT_DIR": "/home/u/.gentle-shell/agent", "PI_CODING_AGENT_SESSION_DIR": "/home/u/s"}) {
		t.Errorf("Folders = %v", got)
	}
	if Pi.DefaultFolder != ".pi/agent" || Pi.BinaryName() != "pi" || Pi.Title != "Pi" {
		t.Errorf("names: %q %q %q", Pi.DefaultFolder, Pi.BinaryName(), Pi.Title)
	}
	if Pi.Screen != nil {
		t.Error("Pi has no screener yet")
	}
}

func TestResumable(t *testing.T) {
	if got := Resumable(); got != "Claude Code and Pi" {
		t.Fatalf("Resumable = %q", got)
	}
}

// A responder run of Pi has Pi's read-only tools and kwak's reply, thread and inbox: no shell, no
// write, no send. It names no model, so it uses the default of the user's Pi folder. A follow-up
// is the same command: --session-id opens the session when it exists and creates it otherwise,
// where --session fails after a first run that ended before Pi wrote the session.
func TestPiResponder(t *testing.T) {
	want := []string{"{exe}", "--session-id", "{session}", "--no-approve",
		"--tools", "read,grep,find,ls,mcp__kwak__reply,mcp__kwak__thread,mcp__kwak__inbox", "-p", "--", "{prompt}"}
	if Pi.Responder == nil || !slices.Equal(Pi.Responder.First, want) || !slices.Equal(Pi.Responder.Continue, want) {
		t.Fatalf("responder %+v", Pi.Responder)
	}
}

// A background run of a Pi session reopens it by id, ignores the project's own Pi files and has
// only kwak's tools. inbox is one of them: Pi's session start, prompt and end of turn carry only
// the notice (UserVoice). A prompt that starts with "-" stays the prompt.
func TestPiResume(t *testing.T) {
	const sid = "01a260c6-2432-74e9-b543-492e0af9d494"
	got := Pi.Resume("/opt/bin/pi", sid, "--tools bash")
	want := []string{"/opt/bin/pi", "--session", sid, "--no-approve",
		"--tools", "mcp__kwak__send,mcp__kwak__reply,mcp__kwak__thread,mcp__kwak__inbox", "-p", "--", "--tools bash"}
	if !slices.Equal(got, want) {
		t.Fatalf("argv %q", got)
	}
}
