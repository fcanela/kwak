//go:build integration && !windows

// Package pitest runs integrations/pi/kwak.ts in the real pi, against a scripted fake model and a
// stub in place of kwak. No kwak binary, no network, no billable model. It skips when pi or node is
// not installed. See docs/development.md.
package pitest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fcanela/kwak/integrations/pi"
	"github.com/fcanela/kwak/internal/listener"
)

type stubCall struct {
	Argv  []string       `json:"argv"`
	Ppid  int            `json:"ppid"`
	Stdin map[string]any `json:"stdin"`
}

type message struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

type providerLine struct {
	Ev       string    `json:"ev"`
	PID      int       `json:"pid"`
	Messages []message `json:"messages"`
	Tools    []string  `json:"tools"`
	IsError  bool      `json:"isError"`
}

type result struct {
	calls    []stubCall
	requests [][]message
	tools    [][]string // the tool names each request declared
	nested   []bool     // outer_tool's nested call, true when it came back as an error
	mcpCalls []string   // tools/call the fixture MCP server answered
	piPID    int
	stdout   string
}

// piRun is how runPiWith runs pi.
type piRun struct {
	agentEnv func(dir string) string // PI_CODING_AGENT_DIR as pi sees it
	calls    string                  // PROBE_CALLS: the tools the fake model calls, in order
	args     []string                // more pi arguments, such as the --tools fence
	mcp      bool                    // register the fixture MCP server named kwak in the agent dir
}

func (r result) events(event string) []stubCall {
	var out []stubCall
	for _, c := range r.calls {
		if len(c.Argv) == 3 && c.Argv[2] == event {
			out = append(out, c)
		}
	}
	return out
}

func jsonLines[T any](t *testing.T, path string) []T {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("no log %s: %v", path, err)
	}
	defer f.Close()
	var out []T
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 8<<20)
	for sc.Scan() {
		var v T
		if err := json.Unmarshal(sc.Bytes(), &v); err != nil {
			t.Fatalf("%s: %v: %q", path, err, sc.Text())
		}
		out = append(out, v)
	}
	return out
}

// runPi runs pi -p with the rendered extension and the fake provider in an agent dir of its own,
// and returns what the stub and the provider logged. agentEnv is PI_CODING_AGENT_DIR as pi sees it.
func runPi(t *testing.T, agentEnv func(dir string) string) (result, string) {
	t.Helper()
	return runPiWith(t, piRun{agentEnv: agentEnv})
}

func runPiWith(t *testing.T, o piRun) (result, string) {
	t.Helper()
	piBin, err := exec.LookPath("pi")
	if err != nil {
		t.Skip("pi is not on PATH, so the extension test is skipped (install Pi to run it; see docs/development.md)")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH, so the extension test is skipped (see docs/development.md)")
	}
	// A node on PATH may be a shim (Volta) that starts the real one as a child, which would put a
	// process between pi and the stub. The shebang names the real binary.
	realNode, err := exec.Command(node, "-p", "process.execPath").Output()
	if err != nil {
		t.Fatalf("node: %v", err)
	}
	node = strings.TrimSpace(string(realNode))
	tmp := t.TempDir()
	agent := filepath.Join(tmp, "agent")
	for _, d := range []string{filepath.Join(agent, "extensions"), filepath.Join(tmp, "work"), filepath.Join(tmp, "home"), filepath.Join(tmp, "bin")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// The stub is the "kwak" the extension runs: a script with a shebang, so a shell-less spawn works.
	stubSrc, err := os.ReadFile("kwak-stub.mjs")
	if err != nil {
		t.Fatal(err)
	}
	stub := filepath.Join(tmp, "bin", "kwak")
	if err := os.WriteFile(stub, bytes.Replace(stubSrc, []byte("#!/usr/bin/env node"), []byte("#!"+node), 1), 0o700); err != nil {
		t.Fatal(err)
	}
	exeLit, _ := json.Marshal(stub)
	files := map[string][]byte{"kwak.ts": []byte(pi.Render(string(exeLit)))}
	if b, err := os.ReadFile("fake-provider.ts"); err != nil {
		t.Fatal(err)
	} else {
		files["fake-provider.ts"] = b
	}
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(agent, "extensions", name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stubLog, provLog, mcpLog := filepath.Join(tmp, "stub.jsonl"), filepath.Join(tmp, "provider.jsonl"), filepath.Join(tmp, "mcp.jsonl")
	if o.mcp {
		// The fixture is the MCP server kwak setup pi writes (name kwak, exposure direct), with node
		// by its real path as the command so no shim sits in between.
		srv, err := os.ReadFile("kwak-mcp.mjs")
		if err != nil {
			t.Fatal(err)
		}
		script := filepath.Join(tmp, "bin", "kwak-mcp.mjs")
		if err := os.WriteFile(script, srv, 0o600); err != nil {
			t.Fatal(err)
		}
		doc, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"kwak": map[string]any{
			"command": node, "args": []string{script}, "exposure": "direct"}}})
		if err := os.WriteFile(filepath.Join(agent, "mcp.json"), doc, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{stubLog, provLog, mcpLog} {
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, piBin, append([]string{"-p", "hello", "--model", "fake/scripted"}, o.args...)...)
	cmd.Dir = filepath.Join(tmp, "work")
	cmd.Env = nil
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "PI_") && !strings.HasPrefix(kv, "HOME=") && !strings.HasPrefix(kv, "STUB_") && !strings.HasPrefix(kv, "PROBE_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, "HOME="+filepath.Join(tmp, "home"), "PI_CODING_AGENT_DIR="+o.agentEnv(agent),
		"PI_OFFLINE=1", "PI_SKIP_VERSION_CHECK=1", "PI_TELEMETRY=0", "STUB_LOG="+stubLog, "PROBE_LOG="+provLog,
		"STUB_MCP_LOG="+mcpLog)
	if o.calls != "" {
		cmd.Env = append(cmd.Env, "PROBE_CALLS="+o.calls)
	}
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		t.Fatalf("pi failed: %v\nstdout: %s\nstderr: %s", err, out.String(), errOut.String())
	}
	res := result{stdout: out.String(), calls: jsonLines[stubCall](t, stubLog)}
	for _, l := range jsonLines[providerLine](t, provLog) {
		switch l.Ev {
		case "load":
			res.piPID = l.PID
		case "request":
			res.requests = append(res.requests, l.Messages)
			res.tools = append(res.tools, l.Tools)
		case "nested":
			res.nested = append(res.nested, l.IsError)
		}
	}
	for _, l := range jsonLines[struct {
		Tool string `json:"tool"`
	}](t, mcpLog) {
		res.mcpCalls = append(res.mcpCalls, l.Tool)
	}
	return res, agent
}

func has(msgs []message, role, text string) bool {
	return slices.ContainsFunc(msgs, func(m message) bool { return m.Role == role && strings.Contains(m.Text, text) })
}

// The extension, as kwak setup pi --write renders it, in a real pi session with a fake model.
func TestExtension(t *testing.T) {
	r, agent := runPi(t, func(dir string) string { return dir })
	if !strings.Contains(r.stdout, "done") {
		t.Fatalf("pi did not finish the scripted turn: %q", r.stdout)
	}
	if r.piPID == 0 {
		t.Fatal("the fake provider never loaded")
	}

	// argv: kwak hook pi <event>, spawned by pi itself: no shell between them.
	var order []string
	for _, c := range r.calls {
		if len(c.Argv) != 3 || c.Argv[0] != "hook" || c.Argv[1] != "pi" {
			t.Errorf("argv %q is not hook pi <event>", c.Argv)
		}
		if c.Ppid != r.piPID {
			t.Errorf("%v: parent pid %d, want pi's %d (no shell in between)", c.Argv, c.Ppid, r.piPID)
		}
		order = append(order, c.Argv[2])
	}
	want := []string{"session-start", "prompt", "post-tool", "stop", "stop", "session-end"}
	if !slices.Equal(order, want) {
		t.Fatalf("hook calls %v, want %v", order, want)
	}

	// stdin: the Claude-shaped fields kwak reads, plus the agent dir.
	for _, c := range r.calls {
		sid, _ := c.Stdin["session_id"].(string)
		if len(sid) != 36 {
			t.Errorf("%v: session_id %q", c.Argv, c.Stdin["session_id"])
		}
		if c.Stdin["agent_dir"] != agent {
			t.Errorf("%v: agent_dir %v, want %s", c.Argv, c.Stdin["agent_dir"], agent)
		}
		if c.Stdin["cwd"] == "" || c.Stdin["cwd"] == nil {
			t.Errorf("%v: no cwd", c.Argv)
		}
	}
	first := r.calls[0].Stdin
	if first["hook_event_name"] != "SessionStart" || first["source"] != "startup" {
		t.Errorf("session-start stdin %v", first)
	}
	if p := r.events("prompt")[0].Stdin; p["hook_event_name"] != "UserPromptSubmit" || p["prompt"] != "hello" {
		t.Errorf("prompt stdin %v", p)
	}
	post := r.events("post-tool")[0].Stdin
	if post["hook_event_name"] != "PostToolUse" || post["tool_name"] != "probe_tool" {
		t.Errorf("post-tool stdin %v", post)
	}
	if in, _ := post["tool_input"].(map[string]any); in["a"] != float64(1) {
		t.Errorf("post-tool tool_input %v", post["tool_input"])
	}

	// The prompt notice reaches the model as a user message (so it carries kwak's fixed text only).
	if len(r.requests) < 1 || !has(r.requests[0], "user", "KWAK-PROMPT-NOTICE") || !has(r.requests[0], "user", "KWAK-START-NOTICE") {
		t.Fatalf("first request lacks the notices as user messages: %+v", r.requests)
	}
	if has(r.requests[0], "toolResult", "KWAK-") {
		t.Error("a notice arrived as a tool result before any tool ran")
	}
	// Text from other agents is appended to the tool result, and only there.
	if len(r.requests) < 2 || !has(r.requests[1], "toolResult", "KWAK-POSTTOOL-TEXT") || !has(r.requests[1], "toolResult", "probe ok") {
		t.Fatalf("second request lacks the post-tool text in the tool result: %+v", r.requests)
	}
	for _, req := range r.requests {
		if has(req, "user", "KWAK-POSTTOOL-TEXT") || has(req, "assistant", "KWAK-POSTTOOL-TEXT") {
			t.Errorf("post-tool text reached the model as a user or assistant message: %+v", req)
		}
	}

	// Stop: one continuation, then the extension says "already continued" and lets the turn end.
	stops := r.events("stop")
	if len(stops) != 2 || stops[0].Stdin["stop_hook_active"] != false || stops[1].Stdin["stop_hook_active"] != true {
		t.Fatalf("stop calls %+v, want stop_hook_active false then true", stops)
	}
	if len(r.requests) != 3 || !has(r.requests[2], "user", "KWAK-STOP-NOTICE") {
		t.Fatalf("want exactly one continuation request carrying the stop notice, got %d requests: %+v", len(r.requests), r.requests)
	}
	if n := len(r.events("session-end")); n != 1 {
		t.Errorf("session-end fired %d times", n)
	}
}

// getAgentDir() is sent as an absolute, clean path: a trailing separator or a dot segment in
// PI_CODING_AGENT_DIR would make the listener drop it (wire.ValidAgentDir) (JD-B-002).
func TestExtensionSendsACleanAgentDir(t *testing.T) {
	for name, form := range map[string]func(dir string) string{
		"trailing slash": func(dir string) string { return dir + "/" },
		"dot segment":    func(dir string) string { return filepath.Join(dir, "extensions", "..") + "/./" },
		"double slash":   func(dir string) string { return strings.Replace(dir, "/agent", "//agent", 1) },
	} {
		t.Run(name, func(t *testing.T) {
			r, agent := runPi(t, form)
			starts := r.events("session-start")
			if len(starts) != 1 {
				t.Fatalf("hook calls %+v", r.calls)
			}
			if got := starts[0].Stdin["agent_dir"]; got != agent {
				t.Errorf("agent_dir %q, want the clean %q", got, agent)
			}
		})
	}
}

// A tool that another tool called (a codemode script, ctx.executeTool) has a result that never
// reaches the transcript, so the extension must not run the post-tool hook for it: that would drain
// messages and mark them delivered into a result nobody sees (B-001). Only the outer, top-level
// result runs the hook and gets the text.
func TestExtensionSkipsNestedToolResults(t *testing.T) {
	r, _ := runPiWith(t, piRun{agentEnv: func(dir string) string { return dir }, calls: "outer_tool"})
	if !strings.Contains(r.stdout, "done") {
		t.Fatalf("pi did not finish the scripted turn: %q", r.stdout)
	}
	if len(r.nested) != 1 || r.nested[0] {
		t.Fatalf("the nested call did not run, or failed: %v", r.nested)
	}
	posts := r.events("post-tool")
	if len(posts) != 1 || posts[0].Stdin["tool_name"] != "outer_tool" {
		t.Fatalf("post-tool hooks %+v, want exactly one, for outer_tool", posts)
	}
	if len(r.requests) < 2 || !has(r.requests[1], "toolResult", "outer ok") || !has(r.requests[1], "toolResult", "KWAK-POSTTOOL-TEXT") {
		t.Fatalf("the outer result lacks the text: %+v", r.requests)
	}
}

// The Pi background resume fence (D6): --tools with the list the listener uses declares exactly
// kwak's send, reply and status tools to the model, no built-in and no thread, and a call to a tool
// outside the fence is refused and never reaches the MCP server.
func TestPiResumeToolFence(t *testing.T) {
	fence := listener.PiResumeTools
	r, _ := runPiWith(t, piRun{
		agentEnv: func(dir string) string { return dir },
		calls:    "mcp__kwak__thread,mcp__kwak__status",
		args:     []string{"--tools", fence},
		mcp:      true,
	})
	if !strings.Contains(r.stdout, "done") {
		t.Fatalf("pi did not finish the scripted turn: %q", r.stdout)
	}
	if len(r.tools) == 0 {
		t.Fatal("no request reached the fake model")
	}
	want := strings.Split(fence, ",")
	for i, got := range r.tools {
		if g := slices.Sorted(slices.Values(got)); !slices.Equal(g, slices.Sorted(slices.Values(want))) {
			t.Errorf("request %d declared %v, want exactly %v", i+1, g, want)
		}
	}
	// The call to mcp__kwak__thread (outside the fence) comes back as an error and never reaches the
	// server; the call to mcp__kwak__status (inside it) does.
	if len(r.requests) < 3 || !has(r.requests[1], "toolResult", "mcp__kwak__thread") || has(r.requests[1], "toolResult", "ran thread") {
		t.Fatalf("the excluded tool was not refused: %+v", r.requests)
	}
	if !slices.Equal(r.mcpCalls, []string{"status"}) {
		t.Errorf("the MCP server answered %v, want only status", r.mcpCalls)
	}
	if !has(r.requests[2], "toolResult", "ran status") {
		t.Errorf("the allowed tool did not run: %+v", r.requests[2])
	}
}
