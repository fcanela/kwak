package listener

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/fcanela/kwak/internal/matrix"
	"github.com/fcanela/kwak/internal/proc"
	"github.com/fcanela/kwak/internal/render"
	"github.com/fcanela/kwak/internal/wire"
	"github.com/fcanela/kwak/internal/wire/wiretest"
)

const cwd = wiretest.ClaudeCwd

var k1, k2 = sessionKey("claude", sid1), sessionKey("claude", sid2)

func TestLinkHookFirst(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	e.child(h, 120)
	e.start(110, "claude", sid1, "startup", cwd)
	if s := e.session(k1); s.HarnessProc != nil {
		t.Fatalf("harness proc set before the MCP hello: %+v", s.HarnessProc)
	}
	c := e.mcp(120, "claude", "")
	if s := e.session(k1); s.HarnessProc == nil || *s.HarnessProc != h || !s.Tools {
		t.Fatalf("hello did not link: %+v", s)
	}
	e.waitAgent(k1)
	if r := e.tool(c, "status", `{}`); !strings.HasPrefix(r.Text, "Agent: @agent.fcanela.8c0d1e2f3a4b5c6d\n") {
		t.Fatalf("status: %+v", r)
	}
}

func TestLinkMCPFirst(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	e.child(h, 120)
	c := e.mcp(120, "claude", "")
	e.clk.instant = true
	if r := e.tool(c, "status", `{}`); r.Text != textNotSeen || !r.IsError {
		t.Fatalf("before the hook: %+v", r)
	}
	e.clk.instant = false
	e.start(110, "claude", sid1, "startup", cwd)
	if s := e.session(k1); s.HarnessProc == nil || *s.HarnessProc != h || !s.Tools {
		t.Fatalf("session start did not attach the open MCP connection: %+v", s)
	}
}

// A Claude Code session that started while the listener was down is unknown until its next hook.
// That hook registers it (decision 47, Q74): the first send fails, and the one after the failed
// send's PostToolUse goes through, with no /clear.
func TestSessionStartedWhileListenerDown(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	c := e.mcp(e.child(h, 120).PID, "claude", sid1)
	e.clk.instant = true
	if r := e.tool(c, "send", `{"text":"which port?"}`); !r.IsError || r.Text != textNotSeen {
		t.Fatalf("first send: %+v", r)
	}
	e.clk.instant = false
	if e.session(k1) != nil {
		t.Fatal("the session was registered without any hook")
	}
	e.hook(110, hookReq("claude", wire.EventPostTool, sid1, cwd))
	if s := e.session(k1); s == nil || s.Cwd != cwd {
		t.Fatalf("the next hook did not register the session: %+v", s)
	}
	e.waitAgent(k1)
	if r := e.tool(c, "send", `{"text":"which port?"}`); r.IsError {
		t.Fatalf("second send: %+v", r)
	}
}

// A session resumed in a new process while the listener was down is taken over at its next hook,
// when its old process is dead (decision 49). Messages that waited for it are delivered there.
func TestSessionResumedWhileListenerDown(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	e.mcp(e.child(h, 120).PID, "claude", "")
	e.start(110, "claude", sid1, "startup", cwd)
	uid := e.waitAgent(k1)
	e.deliver(event("$m", bob, e.clk.Now(), text("which port?", uid)))
	e.procs.Kill(120)
	e.procs.Kill(110)
	e.procs.Kill(100)
	h2 := e.claudeTree(300)
	e.child(h2, 310)
	c := e.mcp(e.child(h2, 320).PID, "claude", "")
	e.clk.instant = true
	if r := e.tool(c, "send", `{"text":"hello"}`); !r.IsError || r.Text != textNotSeen {
		t.Fatalf("first send: %+v", r)
	}
	e.clk.instant = false
	r := e.hook(310, hookReq("claude", wire.EventPostTool, sid1, cwd))
	if !strings.Contains(r.Text, "which port?") {
		t.Fatalf("the next hook did not deliver the waiting message: %+v", r)
	}
	if s := e.session(k1); s.HarnessProc == nil || *s.HarnessProc != h2 {
		t.Fatalf("the session was not taken over: %+v", s)
	}
	if r := e.tool(c, "send", `{"text":"hello"}`); r.IsError {
		t.Fatalf("second send: %+v", r)
	}
}

// endedInLiveProcess starts sid1 in a harness process, ends it there while the process stays alive,
// and leaves a message waiting for it. replaced ends it as /clear does, with a new session in the
// same process; otherwise only its SessionEnd hook runs. It returns the harness process.
func endedInLiveProcess(t *testing.T, e *env, replaced bool) proc.ID {
	t.Helper()
	h := e.claudeTree(100)
	e.child(h, 110)
	e.mcp(e.child(h, 120).PID, "claude", "")
	e.start(110, "claude", sid1, "startup", cwd)
	uid := e.waitAgent(k1)
	e.clk.Advance(time.Minute)
	if replaced {
		e.start(110, "claude", sid2, "clear", cwd)
	} else {
		e.hook(110, hookReq("claude", wire.EventSessionEnd, sid1, cwd))
	}
	if e.session(k1).Ended == nil {
		t.Fatal("the session did not end")
	}
	e.deliver(event("$m", bob, e.clk.Now(), text("which port?", uid)))
	return h
}

// A session that ended while its harness process lives on (/clear, or a switch to another
// session) is resumed in a new process: its SessionStart is accepted, since the old process no
// longer runs it, and the messages that waited for it are delivered there.
func TestEndedSessionResumedWhileItsOldProcessLives(t *testing.T) {
	for name, replaced := range map[string]bool{"replaced by a new session": true, "ended by its hook": false} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.connect()
			h := endedInLiveProcess(t, e, replaced)
			h2 := e.claudeTree(300)
			e.child(h2, 310)
			c := e.mcp(e.child(h2, 320).PID, "claude", "")
			if r := e.start(310, "claude", sid1, "resume", cwd); !strings.Contains(r.Text, "which port?") {
				t.Fatalf("the resume did not deliver the waiting message: %+v", r)
			}
			if s := e.session(k1); s.Ended != nil || s.HarnessProc == nil || *s.HarnessProc != h2 {
				t.Fatalf("the session was not taken over: %+v", s)
			}
			if r := e.tool(c, "send", `{"text":"hello"}`); r.IsError {
				t.Fatalf("send after the resume: %+v", r)
			}
			if s := e.session(k2); replaced && (s.Ended != nil || s.HarnessProc == nil || *s.HarnessProc != h) {
				t.Fatalf("the resume changed the session that replaced it: %+v", s)
			}
		})
	}
}

// After the takeover the old process no longer reaches the session: its MCP server still carries
// the session's id in its environment, but the session now runs in another live process.
func TestOldProcessCannotUseASessionResumedElsewhere(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	old := e.mcp(e.child(h, 120).PID, "claude", sid1)
	e.start(110, "claude", sid1, "startup", cwd)
	uid := e.waitAgent(k1)
	e.hook(110, hookReq("claude", wire.EventSessionEnd, sid1, cwd))
	h2 := e.claudeTree(300)
	e.child(h2, 310)
	e.start(310, "claude", sid1, "resume", cwd)
	e.deliver(event("$m", bob, e.clk.Now(), text("which port?", uid)))
	refused := func(when string) {
		t.Helper()
		e.clk.instant = true
		defer func() { e.clk.instant = false }()
		if r := e.tool(old, "inbox", `{}`); !r.IsError || r.Text != textNotSeen {
			t.Fatalf("the old process's tool call %s: %+v", when, r)
		}
		if n := len(e.items(k1)); n != 1 {
			t.Fatalf("the old process drained %d %s", 1-n, when)
		}
	}
	refused("before the new process's MCP server connected")
	c := e.mcp(e.child(h2, 320).PID, "claude", sid1)
	refused("after it connected")
	if r := e.tool(c, "inbox", `{}`); r.IsError || !strings.Contains(r.Text, "which port?") {
		t.Fatalf("the new process's tool call: %+v", r)
	}
}

// The same when kwak missed the resume (decision 49): the next hook of the new process takes the
// ended session over, also while its old process lives.
func TestEndedSessionTakenAtALaterHookWhileItsOldProcessLives(t *testing.T) {
	e := newEnv(t)
	e.connect()
	endedInLiveProcess(t, e, true)
	h2 := e.claudeTree(300)
	e.child(h2, 310)
	c := e.mcp(e.child(h2, 320).PID, "claude", "")
	r := e.hook(310, hookReq("claude", wire.EventPostTool, sid1, cwd))
	if !strings.Contains(r.Text, "which port?") {
		t.Fatalf("the hook did not deliver the waiting message: %+v", r)
	}
	if s := e.session(k1); s.Ended != nil || s.HarnessProc == nil || *s.HarnessProc != h2 {
		t.Fatalf("the session was not taken over: %+v", s)
	}
	if r := e.tool(c, "send", `{"text":"hello"}`); r.IsError {
		t.Fatalf("send after the hook: %+v", r)
	}
}

// A session joins kwak at its first send, reply or helper call, not at its start (decision 48):
// hooks, status, thread and a reload make no agent.
func TestSessionGetsAgentAtFirstUse(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	c := e.mcp(e.child(h, 120).PID, "claude", "")
	e.start(110, "claude", sid1, "startup", cwd)
	e.hook(110, hookReq("claude", wire.EventPrompt, sid1, cwd))
	e.hook(110, hookReq("claude", wire.EventPostTool, sid1, cwd))
	e.hook(110, hookReq("claude", wire.EventStop, sid1, cwd))
	if r := e.tool(c, "status", `{}`); r.IsError || !strings.HasPrefix(r.Text, "Agent: none yet\n") {
		t.Fatalf("status: %+v", r)
	}
	e.tool(c, "thread", `{"thread":"$nothere"}`)
	e.l.reensure()
	time.Sleep(20 * time.Millisecond)
	if n := e.reg.agentCalls(); n != 0 {
		t.Fatalf("%d POST /agents before the session used kwak", n)
	}
	if r := e.tool(c, "send", `{"text":"which port?"}`); r.IsError {
		t.Fatalf("first send: %+v", r)
	}
	if n := e.reg.agentCalls(); n != 1 || e.session(k1).Agent == "" {
		t.Fatalf("after the first send: %d POST /agents, agent %q", n, e.session(k1).Agent)
	}
}

// A later hook with no folder registers nothing.
func TestLaterHookWithoutFolder(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	e.hook(110, hookReq("claude", wire.EventStop, sid1, ""))
	if e.session(k1) != nil {
		t.Fatal("a hook with no cwd registered the session")
	}
}

// A session the listener saw start is kept in state.json, so after a restart (as when a send
// started the stopped service, spec 5.6) the same MCP server's send goes through.
func TestKnownSessionSendsAfterRestart(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	mcpPID := e.child(h, 120).PID
	e.mcp(mcpPID, "claude", sid1)
	e.start(110, "claude", sid1, "startup", cwd)
	e.waitAgent(k1)
	e.l.save()
	e.l.stop()

	e.l = e.build(Config{ConfigPath: e.confPath})
	e.connect()
	c := e.mcp(mcpPID, "claude", sid1)
	if r := e.tool(c, "send", `{"text":"which port?"}`); r.IsError {
		t.Fatalf("send after the restart: %+v", r)
	}
}

func TestToolWaitsForSessionStart(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	c := e.mcp(e.child(h, 120).PID, "claude", "")
	got := make(chan wire.ToolResponse)
	go func() { got <- e.tool(c, "status", `{}`) }()
	eventually(t, "the tool to wait", func() bool { return e.clk.waiting() > 0 })
	e.start(110, "claude", sid1, "startup", cwd)
	if r := <-got; r.IsError {
		t.Fatalf("tool after a late session start: %+v", r)
	}
}

func TestClearNewestSessionWins(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	c := e.mcp(e.child(h, 120).PID, "claude", sid1)
	e.start(110, "claude", sid1, "startup", cwd)
	e.clk.Advance(time.Minute)
	e.start(110, "claude", sid2, "clear", cwd)
	if s := e.session(k1); s.Ended == nil {
		t.Fatal("/clear did not end the old session")
	}
	e.tool(c, "helper", `{"name":"t"}`)
	if e.session(k2).Helpers["t"] == nil || e.session(k1).Helpers["t"] != nil {
		t.Fatal("the tool call did not go to the newest session")
	}
}

func TestNestedHarnessesStayApart(t *testing.T) {
	e := newEnv(t)
	e.connect()
	outer := e.claudeTree(100)
	e.child(outer, 110)
	bash := e.child(outer, 200)
	inner := e.child(bash, 300)
	e.child(inner, 310)
	ci := e.mcp(e.child(inner, 320).PID, "claude", "")
	co := e.mcp(e.child(outer, 120).PID, "claude", "")
	e.start(110, "claude", sid1, "startup", cwd)
	e.start(310, "claude", sid2, "startup", cwd)
	e.tool(ci, "helper", `{"name":"inner"}`)
	if e.session(k2).Helpers["inner"] == nil || e.session(k1).Helpers["inner"] != nil {
		t.Fatal("inner MCP reached the outer session")
	}
	e.tool(co, "helper", `{"name":"outer"}`)
	if e.session(k1).Helpers["outer"] == nil {
		t.Fatal("outer MCP did not reach its session")
	}
	uid := e.waitAgent(k1)
	e.deliver(event("$m", bob, e.clk.Now(), text("q", uid)))
	if r := e.hook(310, hookReq("claude", wire.EventPrompt, sid1, cwd)); r.Text != "" {
		t.Fatal("the inner harness drained the outer session's inbox")
	}
	if r := e.hook(110, hookReq("claude", wire.EventPrompt, sid1, cwd)); r.Text == "" {
		t.Fatal("the outer harness got nothing")
	}
}

func TestCodexMetaRouting(t *testing.T) {
	e := newEnv(t)
	e.connect()
	app := proc.ID{PID: 500, Start: 500}
	e.procs.Add(app, proc.ID{})
	sh := e.child(app, 510)
	e.child(sh, 511)
	sh2 := e.child(app, 520)
	e.child(sh2, 521)
	c := e.mcp(e.child(app, 530).PID, "codex", "")
	e.start(511, "codex", cx1, "startup", wiretest.CodexCwd)
	e.clk.Advance(time.Minute)
	e.start(521, "codex", cx2, "startup", wiretest.CodexCwd)
	e.tool(c, "helper", `{"name":"t"}`, cx1)
	if e.session(sessionKey("codex", cx1)).Helpers["t"] == nil || e.session(sessionKey("codex", cx2)).Helpers["t"] != nil {
		t.Fatal("_meta.sessionId did not pick the session")
	}
}

func TestCodexToolBeforeAnyHook(t *testing.T) {
	e := newEnv(t)
	e.connect()
	app := proc.ID{PID: 500, Start: 500}
	e.procs.Add(app, proc.ID{})
	c := e.mcp(e.child(app, 530).PID, "codex", "")
	if r := e.tool(c, "status", `{}`, cx1); r.IsError {
		t.Fatalf("untrusted hooks: %+v", r)
	}
	st := e.l.status(&client{pidOK: true})
	if len(st.Sessions) != 1 || st.Sessions[0].Note != "no hook seen for session codex:"+cx1 {
		t.Fatalf("status: %+v", st.Sessions)
	}
}

func TestForgedSessionIDGetsNothing(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	e.start(110, "claude", sid1, "startup", cwd)
	uid := e.waitAgent(k1)
	e.deliver(event("$m", bob, e.clk.Now(), text("q", uid)))
	rogue := e.claudeTree(900)
	e.child(rogue, 910)
	if r := e.hook(910, hookReq("claude", wire.EventPrompt, sid1, cwd)); r.Text != "" || r.Err != "" {
		t.Fatalf("forged prompt: %+v", r)
	}
	if n := len(e.items(k1)); n != 1 {
		t.Fatalf("the forged hook drained %d", 1-n)
	}
}

func TestForgedResumeChangesNothing(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	e.mcp(e.child(h, 120).PID, "claude", "")
	e.start(110, "claude", sid1, "startup", cwd)
	uid := e.waitAgent(k1)
	e.deliver(event("$m", bob, e.clk.Now(), text("q", uid)))
	rogue := e.claudeTree(900)
	e.child(rogue, 910)
	if r := e.start(910, "claude", sid1, "resume", cwd); r.Text != "" {
		t.Fatalf("forged resume printed %q", r.Text)
	}
	if s := e.session(k1); s.Candidates[0] != h || *s.HarnessProc != h || len(s.Inbox.Items) != 1 {
		t.Fatalf("forged resume changed the session: %+v", s)
	}
}

func TestCodexHarnessProcIsNotTheShell(t *testing.T) {
	e := newEnv(t)
	e.connect()
	codex := proc.ID{PID: 300, Start: 300}
	e.procs.Line(codex, proc.ID{PID: 299, Start: 299})
	sh := e.child(codex, 310)
	e.child(sh, 311)
	e.start(311, "codex", cx1, "startup", wiretest.CodexCwd)
	e.procs.Kill(311)
	e.procs.Kill(310)
	sh2 := e.child(codex, 320)
	e.child(sh2, 321)
	e.hook(321, hookReq("codex", wire.EventPrompt, cx1, wiretest.CodexCwd))
	s := e.session(sessionKey("codex", cx1))
	if s.HarnessProc == nil || *s.HarnessProc != codex {
		t.Fatalf("harness proc %+v, want codex %+v", s.HarnessProc, codex)
	}
}

func TestMCPCloseWithLiveHarnessKeepsSession(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	c := e.mcp(e.child(h, 120).PID, "claude", "")
	e.start(110, "claude", sid1, "startup", cwd)
	e.l.mcpClosed(c)
	if s := e.session(k1); s.Ended != nil || s.Tools {
		t.Fatalf("live harness: %+v", s)
	}
	c = e.mcp(e.child(h, 121).PID, "claude", "")
	if !e.session(k1).Tools {
		t.Fatal("a new hello did not re-attach")
	}
	e.procs.Kill(100)
	e.l.mcpClosed(c)
	if e.session(k1).Ended == nil {
		t.Fatal("dead harness: session not ended")
	}
}

func TestHelloInsideGraceCancelsClose(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	e.mcp(e.child(h, 120).PID, "claude", "")
	e.start(110, "claude", sid1, "startup", cwd)
	e.waitAgent(k1)
	e.hook(110, hookReq("claude", wire.EventSessionEnd, sid1, cwd))
	e.clk.Advance(5 * time.Minute)
	e.mcp(e.child(h, 121).PID, "claude", "")
	if s := e.session(k1); s.Ended != nil || s.CloseDue != nil {
		t.Fatalf("hello inside the grace: %+v", s)
	}
	e.clk.Advance(10 * time.Minute)
	e.l.deadlines()
	if len(e.reg.closes) != 0 {
		t.Fatalf("closed after a re-attach: %v", e.reg.closes)
	}
}

func TestConnectionCloseEndsOnlyDeadHarness(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h1, h2 := e.claudeTree(100), e.claudeTree(200)
	e.child(h1, 110)
	e.child(h2, 210)
	c1 := e.mcp(e.child(h1, 120).PID, "claude", "")
	e.mcp(e.child(h2, 220).PID, "claude", "")
	e.start(110, "claude", sid1, "startup", cwd)
	e.start(110, "claude", sid3, "clear", cwd)
	e.start(210, "claude", sid2, "startup", cwd)
	e.procs.Kill(100)
	e.l.mcpClosed(c1)
	if e.session(sessionKey("claude", sid3)).Ended == nil || e.session(k1).Ended == nil {
		t.Fatal("sessions of the dead harness still live")
	}
	if e.session(k2).Ended != nil {
		t.Fatal("the other harness's session ended")
	}
}

func TestLivenessTickerEndsDeadHarness(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	e.mcp(e.child(h, 120).PID, "claude", "")
	e.start(110, "claude", sid1, "startup", cwd)
	e.l.liveness()
	if e.session(k1).Ended != nil {
		t.Fatal("ended while alive")
	}
	e.procs.Kill(100)
	e.l.liveness()
	if e.session(k1).Ended == nil {
		t.Fatal("ticker missed the dead harness")
	}
}

func TestSourcesAndAgents(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	e.mcp(e.child(h, 120).PID, "claude", "")
	e.start(110, "claude", sid1, "startup", cwd)
	uid := e.waitAgent(k1)
	if uid != wiretest.ClaudeAgent || e.reg.agentCalls() != 1 {
		t.Fatalf("startup: %s, %d calls", uid, e.reg.agentCalls())
	}
	e.start(110, "claude", sid1, "compact", cwd)
	time.Sleep(10 * time.Millisecond)
	if e.reg.agentCalls() != 1 {
		t.Fatal("compact minted")
	}
	e.hook(110, hookReq("claude", wire.EventSessionEnd, sid1, cwd))
	e.clk.Advance(closeGrace)
	e.l.deadlines()
	if len(e.reg.closes) != 1 || e.reg.closes[0][0] != uid || !e.session(k1).AgentClosed {
		t.Fatalf("close after grace: %v", e.reg.closes)
	}
	e.start(110, "claude", sid1, "resume", cwd)
	if got := e.waitAgent(k1); got != uid || e.reg.agentCalls() != 2 {
		t.Fatalf("resume: %s, %d calls", got, e.reg.agentCalls())
	}
	e.start(110, "claude", sid2, "clear", cwd)
	if e.waitAgent(k2) == uid || e.session(k1).Ended == nil {
		t.Fatal("clear: no new agent, or the old session lives on")
	}
}

func TestResumeCancelsClose(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	e.start(110, "claude", sid1, "startup", cwd)
	e.waitAgent(k1)
	e.hook(110, hookReq("claude", wire.EventSessionEnd, sid1, cwd))
	e.clk.Advance(9 * time.Minute)
	e.start(110, "claude", sid1, "resume", cwd)
	e.clk.Advance(5 * time.Minute)
	e.l.deadlines()
	if len(e.reg.closes) != 0 {
		t.Fatal("closed after a resume inside the grace")
	}
}

func TestEnsureSingleFlight(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	c := e.mcp(e.child(h, 120).PID, "claude", "")
	e.reg.gate = make(chan struct{})
	e.start(110, "claude", sid1, "startup", cwd)
	done := make(chan wire.ToolResponse)
	for range 2 {
		go func() { done <- e.tool(c, "send", `{"text":"which port?"}`) }()
	}
	eventually(t, "the first call", func() bool { return e.reg.agentCalls() == 1 })
	close(e.reg.gate)
	<-done
	<-done
	e.waitAgent(k1)
	if n := e.reg.agentCalls(); n != 1 {
		t.Fatalf("%d POST /agents for one session", n)
	}
}

func TestStaleUnknownTokenRemintSkipped(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	e.start(110, "claude", sid1, "startup", cwd)
	e.waitAgent(k1)
	e.l.mu.Lock()
	old := e.l.tokens[wiretest.ClaudeAgent]
	e.l.tokens[wiretest.ClaudeAgent] = "tok-newer"
	e.l.mu.Unlock()
	_, tok, _ := e.l.remint(context.Background(), k1, "", old)
	if tok != "tok-newer" || e.reg.agentCalls() != 1 {
		t.Fatalf("token %s, %d calls", tok, e.reg.agentCalls())
	}
	_, tok, _ = e.l.remint(context.Background(), k1, "", "tok-newer")
	if tok == "tok-newer" || e.reg.agentCalls() != 2 {
		t.Fatalf("current token not re-minted: %s, %d calls", tok, e.reg.agentCalls())
	}
}

func TestSendRemintsOnUnknownToken(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	c := e.mcp(e.child(h, 120).PID, "claude", "")
	e.start(110, "claude", sid1, "startup", cwd)
	e.waitAgent(k1)
	e.room.revoked["tok-agent-0001"] = true
	r := e.tool(c, "send", `{"text":"hi"}`)
	if r.IsError || len(e.room.sent) != 1 || e.room.sent[0].token != "tok-agent-0002" {
		t.Fatalf("send after a revoked token: %+v %+v", r, e.room.sent)
	}
}

func TestSendRetriesNetworkErrorWithSameTxn(t *testing.T) {
	e := newEnv(t)
	e.connect()
	e.claudeLive()
	e.fixtureProcs()
	c := e.mcp(claudeMCP.PID, "claude", "")
	e.room.sendErr = []error{context.DeadlineExceeded}
	r := e.tool(c, "send", `{"text":"hi"}`)
	if r.IsError || len(e.room.sent) != 1 {
		t.Fatalf("%+v", r)
	}
	e.room.sendErr = []error{&matrix.Error{Status: 403, Code: "M_FORBIDDEN", Msg: "no"}}
	if r := e.tool(c, "send", `{"text":"hi"}`); !r.IsError || !strings.HasPrefix(r.Text, "Not sent: the homeserver answered HTTP 403") {
		t.Fatalf("%+v", r)
	}
}

func TestHookInputChecks(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	dir := t.TempDir()
	for _, c := range []struct {
		sid, cwd, event string
		ok              bool
	}{
		{sid1, dir, wire.EventSessionStart, true},
		{strings.ToUpper(sid1), dir, wire.EventSessionStart, true},
		{"-rf", dir, wire.EventPrompt, false},
		{sid1, dir + "/", wire.EventPrompt, false},
		{sid1, dir + "/missing", wire.EventPrompt, false},
		{sid1, "", wire.EventSessionStart, false},
		{sid1, "", wire.EventPrompt, true},
	} {
		r := e.hook(110, hookReq("claude", c.event, c.sid, c.cwd))
		if r.OK != c.ok {
			t.Errorf("%q %q %s: ok %v", c.sid, c.cwd, c.event, r.OK)
		}
	}
	if e.session(k1) == nil {
		t.Fatal("an upper-case id was not canonicalised")
	}
}

func TestForgedResumeBeforeHarnessKnown(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	e.start(110, "claude", sid1, "startup", cwd)
	uid := e.waitAgent(k1)
	e.deliver(event("$m", bob, e.clk.Now(), text("secret q", uid)))
	rogue := e.claudeTree(900)
	e.child(rogue, 910)
	if r := e.start(910, "claude", sid1, "resume", cwd); r.Text != "" {
		t.Fatalf("forged resume printed %q", r.Text)
	}
	if r := e.hook(910, hookReq("claude", wire.EventPrompt, sid1, cwd)); r.Text != "" {
		t.Fatalf("rogue prompt hook printed %q", r.Text)
	}
	if r := e.hook(110, hookReq("claude", wire.EventPrompt, sid1, cwd)); !strings.Contains(r.Text, "| secret q") {
		t.Fatalf("own prompt hook got %q", r.Text)
	}
}

func TestResumeFromSameShellWithoutKnownHarness(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	e.start(110, "claude", sid1, "startup", cwd)
	uid := e.waitAgent(k1)
	e.hook(110, hookReq("claude", wire.EventSessionEnd, sid1, cwd))
	e.procs.Kill(110)
	e.procs.Kill(100)
	e.deliver(event("$m", bob, e.clk.Now(), text("held q", uid)))
	h2 := proc.ID{PID: 200, Start: 200}
	e.procs.Add(h2, proc.ID{PID: 99, Start: 99})
	e.child(h2, 210)
	if r := e.start(210, "claude", sid1, "resume", cwd); !strings.Contains(r.Text, "| held q") {
		t.Fatalf("resume printed %q", r.Text)
	}
}

// queue.add puts an item after every waiting item sent at the same time or earlier; an item with
// no send time goes last; a known id is not added twice (decision 38, Q28 (c)).
func TestQueueAddKeepsSendOrder(t *testing.T) {
	t0 := at("2026-11-12T10:00:00Z")
	var q queue
	for _, it := range []render.Item{
		{EventID: "$b", SentAt: t0.Add(2 * time.Second)},
		{EventID: "$d", SentAt: t0.Add(4 * time.Second)},
		{EventID: "$a", SentAt: t0},
		{EventID: "$c", SentAt: t0.Add(2 * time.Second)},
		{EventID: "kwak-notice"},
		{EventID: "$e", SentAt: t0.Add(3 * time.Second)},
	} {
		if !q.add(it) {
			t.Fatalf("%s not added", it.EventID)
		}
	}
	if q.add(render.Item{EventID: "$c", SentAt: t0}) {
		t.Fatal("a waiting id was added twice")
	}
	var got []string
	for _, it := range q.Items {
		got = append(got, it.EventID)
	}
	if want := "$a $b $c $d kwak-notice $e"; strings.Join(got, " ") != want {
		t.Fatalf("order %v, want %s", got, want)
	}
}
