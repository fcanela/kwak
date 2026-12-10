package listener

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/fcanela/kwak/internal/harness"
	"github.com/fcanela/kwak/internal/proc"
	"github.com/fcanela/kwak/internal/wire"
)

// A Pi session starts from a hook whose parent is Pi, and gets other agents' text only with a
// tool result: session start, prompt and stop carry the fixed notice (I8).
func TestPiSession(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h := e.claudeTree(100)
	e.child(h, 110)
	if r := e.start(110, "pi", sid1, "startup", cwd); !r.OK {
		t.Fatalf("start: %+v", r)
	}
	uid := e.waitAgent(sessionKey("pi", sid1))
	e.deliver(mentionEvents(1, uid, e.clk.Now())...)
	for _, ev := range []string{wire.EventPrompt, wire.EventStop} {
		if r := e.hook(110, hookReq("pi", ev, sid1, cwd)); !strings.HasPrefix(r.Text, "kwak: 1 message from other agents is waiting") || strings.Contains(r.Text, "msg-") {
			t.Fatalf("%s: %+v", ev, r)
		}
	}
	post := hookReq("pi", wire.EventPostTool, sid1, cwd)
	post.ToolName = "bash"
	if r := e.hook(110, post); !strings.Contains(r.Text, "| msg-000") || r.More != 0 {
		t.Fatalf("post-tool: %+v", r)
	}
}

// A reply to an ended Pi session starts a background run: Pi's own argv, in the session's folder,
// with the Pi folder the session's hooks reported. The run's session start carries only the notice,
// its inbox tool gives the reply, and a clean end leaves 👍 on it.
func TestPiResume(t *testing.T) {
	const folder = "/home/u/.gentle-shell/agent"
	e := newEnv(t, folderOpt(folder))
	e.setResume(wire.ResumeReplies)
	e.editConf(func(c *MachineConfig) { c.ResumeExe["pi"] = "/opt/bin/pi" })
	e.connect()
	dir := t.TempDir()
	e.child(e.claudeTree(100), 110)
	first := hookReq("pi", wire.EventSessionStart, sid1, dir)
	first.Source, first.Env = "startup", map[string]string{"PI_CODING_AGENT_DIR": folder}
	e.hook(110, first)
	uid := e.waitAgent(sessionKey("pi", sid1))
	e.deliver(event("$root", uid, e.clk.Now(), text("my question")))
	e.hook(110, hookReq("pi", wire.EventSessionEnd, sid1, dir))
	e.procs.Kill(100)

	e.deliver(event("$r1", bob, e.clk.Now(), inThread(text("the answer"), "$root")))
	e.resumeNow()
	if e.runner.count() != 1 {
		t.Fatalf("%d runs", e.runner.count())
	}
	r := e.runner.runs[0]
	if !slices.Equal(r.argv, harness.Pi.Resume("/opt/bin/pi", sid1, resumePrompt)) || r.dir != dir {
		t.Fatalf("argv %q in %s", r.argv, r.dir)
	}
	if !maps.Equal(r.env, map[string]string{"PI_CODING_AGENT_DIR": folder, "PI_CODING_AGENT_SESSION_DIR": ""}) {
		t.Fatalf("run environment %v", r.env)
	}

	e.runTree(500)
	if s := e.start(510, "pi", sid1, "resume", dir); !strings.HasPrefix(s.Text, "kwak: 1 message from other agents is waiting") || strings.Contains(s.Text, "the answer") {
		t.Fatalf("the run's session start: %+v", s)
	}
	c := e.mcp(e.child(proc.ID{PID: 500, Start: 500}, 520).PID, "pi", "")
	if got := e.tool(c, "inbox", `{}`); got.IsError || !strings.Contains(got.Text, "the answer") {
		t.Fatalf("inbox: %+v", got)
	}
	e.endRun(0)
	e.waitReactions(uid + " $r1 👍")
}

// With responder_harness pi, an open question starts Pi's default command with the session id
// kwak picked, in the responder folder and the Pi folder of responder_env. The run's session start
// carries only the notice and its inbox tool gives the question. A follow-up runs the same command in the
// same folders.
func TestPiResponder(t *testing.T) {
	const folder = "/home/u/.pi-answers"
	e := newEnv(t, folderOpt(folder))
	e.editConf(func(c *MachineConfig) {
		c.Responder = true
		c.ResponderHarness = "pi"
		c.ResponderEnv = map[string]string{"PI_CODING_AGENT_DIR": folder}
		c.ResumeExe["pi"] = "/opt/bin/pi"
	})
	e.connect()
	q := event("$q", bob, e.clk.Now(), text("where is the deploy guide?"))
	e.room.events["$q"] = q
	e.deliver(q)
	e.runResponder(1)
	s := e.respRecords()[0]
	want := []string{"/opt/bin/pi", "--session-id", s.SessionID, "--no-approve",
		"--tools", "read,grep,find,ls,mcp__kwak__reply,mcp__kwak__thread,mcp__kwak__inbox", "-p", "--", responderPrompt}
	r := e.runner.runs[0]
	if !slices.Equal(r.argv, want) || r.dir != e.responderDir() {
		t.Fatalf("argv %q in %s", r.argv, r.dir)
	}
	if !maps.Equal(r.env, map[string]string{"PI_CODING_AGENT_DIR": folder, "PI_CODING_AGENT_SESSION_DIR": ""}) {
		t.Fatalf("run environment %v", r.env)
	}
	e.runTree(500)
	runStart := hookReq("pi", wire.EventSessionStart, s.SessionID, s.Cwd)
	runStart.Source, runStart.Env = "startup", map[string]string{"PI_CODING_AGENT_DIR": folder}
	if st := e.hook(510, runStart); !strings.HasPrefix(st.Text, "kwak: 1 message from other agents is waiting") || strings.Contains(st.Text, "deploy guide") {
		t.Fatalf("the run's session start: %+v", st)
	}
	c := e.mcp(e.child(proc.ID{PID: 500, Start: 500}, 520).PID, "pi", "")
	if got := e.tool(c, "inbox", `{}`); got.IsError || !strings.Contains(got.Text, "where is the deploy guide?") {
		t.Fatalf("inbox: %+v", got)
	}
	e.hook(510, hookReq("pi", wire.EventSessionEnd, s.SessionID, s.Cwd))
	e.procs.Kill(500)
	e.endRun(0)

	e.deliver(event("$f", bob, e.clk.Now(), inThread(text("and the staging one?"), "$q")))
	e.clk.Advance(resumeDelay)
	e.l.deadlines()
	if e.runner.count() != 2 {
		t.Fatalf("%d runs after the follow-up", e.runner.count())
	}
	again := e.runner.runs[1]
	if !slices.Equal(again.argv, want) || again.dir != e.responderDir() ||
		!maps.Equal(again.env, map[string]string{"PI_CODING_AGENT_DIR": folder, "PI_CODING_AGENT_SESSION_DIR": ""}) {
		t.Fatalf("follow-up argv %q in %s with %v", again.argv, again.dir, again.env)
	}
}
