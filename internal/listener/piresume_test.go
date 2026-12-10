package listener

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fcanela/kwak/internal/proc"
	"github.com/fcanela/kwak/internal/wire"
	"github.com/fcanela/kwak/internal/wire/wiretest"
)

// Background resume and the responder for Pi (spec 5.11, 5.18, 6.5, D5, D6).

var piOtherD = wiretest.AbsDir("srv", "pi", "other-agent")

const piSession = "pi:" + pi1

// piExe is an absolute path on every OS, because a run needs an absolute program path.
var piExe = wiretest.AbsDir("opt", "bin", "pi")

// endedPi starts a Pi session at pid p with the given agent dir, roots a thread as its agent and
// ends it, like endedClaude.
func (e *env) endedPi(p int, sid, dir, agentDir, root string) string {
	e.t.Helper()
	_, uid := e.piSession(p, sid, dir, agentDir)
	e.deliver(event(root, uid, e.clk.Now(), text("my question")))
	e.hook(p+10, hookReq(wire.HarnessPi, wire.EventSessionEnd, sid, dir))
	return uid
}

// piResumeEnv is a resume env with the path of pi recorded, as kwak config resume-exe --harness pi.
func piResumeEnv(t *testing.T, edit ...func(*MachineConfig)) *env {
	t.Helper()
	e := newEnv(t)
	e.editConf(func(c *MachineConfig) {
		c.Resume = []string{wire.ResumeReplies}
		c.ResumeExe[wire.HarnessPi] = piExe
		c.PiAgentDirs = []string{piAgentD, piOtherD} // approved by the owner (JD-A-003)
		for _, f := range edit {
			f(c)
		}
	})
	e.connect()
	return e
}

// replyAndRun delivers a reply in $root and lets the debounce pass.
func (e *env) replyAndRun() {
	e.t.Helper()
	e.deliver(event("$r1", bob, e.clk.Now(), inThread(text("a stranger's text"), "$root")))
	e.clk.Advance(resumeDelay)
	e.l.deadlines()
}

// A Pi session is resumed with pi's own flags: the prompt right after -p, --session with the id,
// and --tools naming only kwak's three tools (D6). No -ne: the user's environment may need its
// extensions. It runs in the session's cwd, with PI_CODING_AGENT_DIR from the session's agent dir
// (D5), and other agents' text is never in the argv.
func TestPiResumeArgvCwdAndEnv(t *testing.T) {
	e := piResumeEnv(t)
	dir := t.TempDir()
	e.endedPi(100, pi1, dir, piAgentD, "$root")
	e.replyAndRun()
	if e.runner.count() != 1 {
		t.Fatalf("%d runs", e.runner.count())
	}
	r := e.runner.runs[0]
	if len(r.argv) != 7 || r.argv[0] != piExe || r.argv[1] != "-p" || r.argv[3] != "--session" || r.argv[4] != pi1 ||
		r.argv[5] != "--tools" || r.argv[6] != "mcp__kwak__send,mcp__kwak__reply,mcp__kwak__status" {
		t.Fatalf("argv %q", r.argv)
	}
	if r.dir != dir {
		t.Fatalf("run in %s, want the session's cwd %s", r.dir, dir)
	}
	if !slices.Equal(r.env, []string{"PI_CODING_AGENT_DIR=" + piAgentD}) {
		t.Fatalf("env %q", r.env)
	}
	// Pi shows the messages only with a tool result: the prompt must send the run to a kwak tool.
	p := r.argv[2]
	for _, want := range []string{"kwak resumed this session in the background", "status tool", "arrive with its result",
		"call kwak's reply tool once", "with dont_know true when you do not know it", "Your user is not watching this run."} {
		if !strings.Contains(p, want) {
			t.Errorf("the prompt lacks %q: %q", want, p)
		}
	}
	for _, a := range r.argv {
		if strings.Contains(a, "stranger") || a == "-ne" || a == "--no-extensions" {
			t.Fatalf("argv has %q", a)
		}
	}
	hex, _ := wire.SessionHex(pi1)
	if _, err := os.Stat(filepath.Join(e.dir, "resume", hex+".log")); err != nil {
		t.Fatal(err)
	}
}

// The Pi environment of a run: the session's agent dir wins over the machine's pi_agent_dir, which
// is the fallback, and with neither the run adds nothing and inherits the listener's environment.
func TestPiResumeEnvChoice(t *testing.T) {
	for _, c := range []struct {
		name, session, machine string
		want                   []string
	}{
		{"session's dir", piAgentD, "", []string{"PI_CODING_AGENT_DIR=" + piAgentD}},
		{"session's dir wins over the machine's", piOtherD, piMachineD, []string{"PI_CODING_AGENT_DIR=" + piOtherD}},
		{"machine's dir as fallback", "", piMachineD, []string{"PI_CODING_AGENT_DIR=" + piMachineD}},
		{"neither: inherit", "", "", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := piResumeEnv(t, func(m *MachineConfig) { m.PiAgentDir = c.machine })
			e.endedPi(100, pi1, t.TempDir(), c.session, "$root")
			e.replyAndRun()
			if e.runner.count() != 1 {
				t.Fatalf("%d runs", e.runner.count())
			}
			if got := e.runner.runs[0].env; !slices.Equal(got, c.want) {
				t.Fatalf("env %q, want %q", got, c.want)
			}
		})
	}
}

// pi_agent_dir is read live, at the run's start, like the triggers: no restart is needed.
func TestPiResumeReadsThePiAgentDirLive(t *testing.T) {
	e := piResumeEnv(t)
	e.endedPi(100, pi1, t.TempDir(), "", "$root")
	e.editConf(func(c *MachineConfig) { c.PiAgentDir = piLateD })
	e.replyAndRun()
	if e.runner.count() != 1 || !slices.Equal(e.runner.runs[0].env, []string{"PI_CODING_AGENT_DIR=" + piLateD}) {
		t.Fatalf("runs %d", e.runner.count())
	}
}

// Claude runs still add no environment, and Codex stays skipped (DV-14) even with its path set.
func TestPiResumeKeepsClaudeAndCodexAsTheyWere(t *testing.T) {
	e := piResumeEnv(t, func(m *MachineConfig) {
		m.ResumeExe[wire.HarnessCodex] = wiretest.AbsDir("opt", "bin", "codex")
		m.PiAgentDir = piMachineD
	})
	e.endedClaude(100, sid1, t.TempDir(), "$root")
	e.replyAndRun()
	if e.runner.count() != 1 || e.runner.runs[0].env != nil || e.runner.runs[0].argv[0] != "/opt/bin/claude" {
		t.Fatalf("claude run: %+v", e.runner.runs)
	}
	codex := proc.ID{PID: 300, Start: 300}
	e.procs.Line(codex, proc.ID{PID: 299, Start: 299})
	e.child(e.child(codex, 310), 311)
	dir := t.TempDir()
	e.start(311, wire.HarnessCodex, cx1, "startup", dir)
	key := sessionKey(wire.HarnessCodex, cx1)
	uid := e.waitAgent(key)
	e.deliver(event("$croot", uid, e.clk.Now(), text("q")))
	e.hook(311, hookReq(wire.HarnessCodex, wire.EventSessionEnd, cx1, dir))
	e.deliver(event("$c1", bob, e.clk.Now(), inThread(text("a"), "$croot")))
	e.clk.Advance(resumeDelay)
	e.l.deadlines()
	if e.runner.count() != 1 {
		t.Fatalf("a Codex session was resumed: %d runs", e.runner.count())
	}
}

// A Pi session finds its session by the cwd it was started in (a different cwd makes pi ask to
// fork and run nothing, exit 0). With no cwd, or a cwd that is gone, no run starts and the log
// says why; the message waits.
func TestPiResumeNeedsItsCwd(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		e := piResumeEnv(t)
		dir := filepath.Join(t.TempDir(), "gone")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		e.endedPi(100, pi1, dir, piAgentD, "$root")
		if err := os.Remove(dir); err != nil {
			t.Fatal(err)
		}
		e.replyAndRun()
		if e.runner.count() != 0 {
			t.Fatal("a run started in a cwd that is gone")
		}
		e.waitLog("background resume skipped", "cwd")
		if e.l.status(&client{pidOK: true}).ResumeRuns != 0 {
			t.Fatal("a skipped run was counted")
		}
	})
	// A hook with no cwd never makes an agent, so the plan is checked on a record made by hand.
	t.Run("empty", func(t *testing.T) {
		e := piResumeEnv(t)
		argv, env, _, why := e.l.runPlan(&session{Key: piSession, Harness: wire.HarnessPi, SessionID: pi1, AgentDir: piAgentD}, nil)
		if argv != nil || env != nil || !strings.Contains(why, "cwd") {
			t.Fatalf("plan %q %q, why %q", argv, env, why)
		}
	})
}

// Without the path of pi recorded, no run starts and the log says so, as for Claude Code.
func TestPiResumeNeedsItsExe(t *testing.T) {
	e := piResumeEnv(t, func(m *MachineConfig) { delete(m.ResumeExe, wire.HarnessPi) })
	e.endedPi(100, pi1, t.TempDir(), piAgentD, "$root")
	e.replyAndRun()
	if e.runner.count() != 0 {
		t.Fatal("a run started with no pi path")
	}
	e.waitLog("background resume skipped", "no resume-exe")
}

// The run's own SessionStart comes from the pi process the listener started: it is seen (⏳ for
// the messages that started it), "you win" does not stop it, and the extension's post-tool hook
// (the Pi way to show messages) prints them and marks them printed.
func TestPiResumeRunIsSeen(t *testing.T) {
	e := piResumeEnv(t)
	dir := t.TempDir()
	uid := e.endedPi(100, pi1, dir, piAgentD, "$root")
	e.procs.Kill(100)
	e.replyAndRun()
	if e.runner.count() != 1 {
		t.Fatalf("%d runs", e.runner.count())
	}
	e.runTree(500)
	r := hookReq(wire.HarnessPi, wire.EventSessionStart, pi1, dir)
	r.Source, r.AgentDir = "startup", piAgentD
	e.hook(510, r)
	e.waitReactions(uid + " $r1 ⏳")
	e.l.mu.Lock()
	seen := e.l.running[piSession].seen
	e.l.mu.Unlock()
	if !seen {
		t.Fatal("the run's SessionStart was not recognised as its own")
	}
	out := e.hook(510, hookReq(wire.HarnessPi, wire.EventPostTool, pi1, dir))
	if !strings.Contains(out.Text, "a stranger's text") {
		t.Fatalf("post-tool printed %q", out.Text)
	}
	e.hook(510, hookReq(wire.HarnessPi, wire.EventSessionEnd, pi1, dir))
	e.procs.Kill(500)
	e.endRun(0)
}

// ---- the responder on Pi (spec 5.18) ----

func piResponderEnv(t *testing.T, edit ...func(*MachineConfig)) *env {
	t.Helper()
	return responderEnv(t, append([]func(*MachineConfig){func(c *MachineConfig) {
		c.ResponderHarness = wire.HarnessPi
		c.ResumeExe[wire.HarnessPi] = piExe
		c.PiAgentDir = piMachineD
	}}, edit...)...)
}

// With responder_harness pi, a question gets a Pi record with a version 4 UUID, whose first run
// starts that session id with read-only tools and kwak's reply and status, and whose follow-up
// resumes it from the same folder. The Pi environment is always the machine's pi_agent_dir, which the
// owner set: an agent dir a hook reports never changes a responder run's environment (JD-A-003). The Claude default is covered by
// TestResponderAnswersAnOpenQuestion.
func TestPiResponderFirstRunAndFollowUp(t *testing.T) {
	e := piResponderEnv(t)
	e.deliver(event("$q", bob, e.clk.Now(), text("where is the deploy guide?")))
	recs := e.respRecords()
	if len(recs) != 1 {
		t.Fatalf("%d records", len(recs))
	}
	s := recs[0]
	if _, err := wire.ValidSessionID(s.SessionID); err != nil || s.SessionID[14] != '4' || s.Harness != wire.HarnessPi ||
		s.Key != "pi:"+s.SessionID || s.Cwd != e.responderDir() || !s.Responder {
		t.Fatalf("record %+v", s)
	}
	e.runResponder(1)
	r := e.runner.runs[0]
	if len(r.argv) != 7 || r.argv[0] != piExe || r.argv[1] != "-p" || r.argv[3] != "--session-id" || r.argv[4] != s.SessionID ||
		r.argv[5] != "--tools" || r.argv[6] != "read,grep,find,ls,mcp__kwak__reply,mcp__kwak__status" || r.dir != e.responderDir() {
		t.Fatalf("argv %q in %s", r.argv, r.dir)
	}
	for _, want := range []string{"Follow the rules in AGENTS.md", "status tool", "arrive with its result", "reply tool exactly once"} {
		if !strings.Contains(r.argv[2], want) {
			t.Errorf("the prompt lacks %q: %q", want, r.argv[2])
		}
	}
	if strings.Contains(strings.Join(r.argv, " "), "deploy guide") {
		t.Fatal("the question is in the argv")
	}
	if !slices.Equal(r.env, []string{"PI_CODING_AGENT_DIR=" + piMachineD}) {
		t.Fatalf("env %q", r.env)
	}
	if b, err := os.ReadFile(filepath.Join(e.responderDir(), "AGENTS.md")); err != nil || string(b) != ResponderAgents {
		t.Fatalf("AGENTS.md: %q %v", b, err)
	}

	e.runTree(500)
	start := hookReq(wire.HarnessPi, wire.EventSessionStart, s.SessionID, s.Cwd)
	start.Source, start.AgentDir = "startup", piOtherD
	e.hook(510, start)
	out := e.hook(510, hookReq(wire.HarnessPi, wire.EventPostTool, s.SessionID, s.Cwd))
	if !strings.Contains(out.Text, "where is the deploy guide?") {
		t.Fatalf("post-tool printed %q", out.Text)
	}
	e.hook(510, hookReq(wire.HarnessPi, wire.EventSessionEnd, s.SessionID, s.Cwd))
	e.procs.Kill(500)
	e.endRun(0)

	e.deliver(event("$f2", bob, e.clk.Now(), inThread(text("and the staging one?"), "$q")))
	e.clk.Advance(resumeDelay)
	e.l.deadlines()
	if e.runner.count() != 2 {
		t.Fatalf("%d runs after the follow-up", e.runner.count())
	}
	f := e.runner.runs[1]
	if len(f.argv) != 7 || f.argv[3] != "--session" || f.argv[4] != s.SessionID || f.argv[5] != "--tools" ||
		f.argv[6] != r.argv[6] || f.dir != s.Cwd || !slices.Equal(f.env, []string{"PI_CODING_AGENT_DIR=" + piMachineD}) {
		t.Fatalf("follow-up %q in %s env %q", f.argv, f.dir, f.env)
	}
}

// A Pi responder with no pi path starts no run and says so; a user's own command pair is used as
// written for a Pi record too, with {exe} as the path of pi, and still gets the Pi environment.
func TestPiResponderExeAndCustomCommand(t *testing.T) {
	e := piResponderEnv(t, func(c *MachineConfig) { delete(c.ResumeExe, wire.HarnessPi) })
	e.deliver(event("$q", bob, e.clk.Now(), text("one?")))
	e.clk.Advance(resumeDelay)
	e.l.deadlines()
	if e.runner.count() != 0 {
		t.Fatal("a run started with no pi path")
	}
	e.waitLog("background resume skipped", "no path of pi")

	e = piResponderEnv(t, func(c *MachineConfig) {
		c.ResponderPrompt = "answer it"
		c.ResponderCommand = []string{"{exe}", "-p", "{prompt}", "--session-id", "{session}", "--tools", "read"}
		c.ResponderContinue = []string{"{exe}", "-p", "{prompt}", "--session", "{session}", "--tools", "read"}
	})
	e.deliver(event("$q", bob, e.clk.Now(), text("one?")))
	e.runResponder(1)
	s := e.respRecords()[0]
	want := []string{piExe, "-p", "answer it", "--session-id", s.SessionID, "--tools", "read"}
	if r := e.runner.runs[0]; !slices.Equal(r.argv, want) || !slices.Equal(r.env, []string{"PI_CODING_AGENT_DIR=" + piMachineD}) {
		t.Fatalf("argv %q env %q", r.argv, r.env)
	}
}

// Claude stays the responder when the key is missing or names a harness kwak cannot run as one.
func TestResponderHarnessDefaultsToClaude(t *testing.T) {
	for _, h := range []wire.Harness{"", wire.HarnessCodex} {
		e := responderEnv(t, func(c *MachineConfig) { c.ResponderHarness = h; c.PiAgentDir = piMachineD })
		e.deliver(event("$q", bob, e.clk.Now(), text("one?")))
		s := e.respRecords()[0]
		e.runResponder(1)
		if s.Harness != wire.HarnessClaude || e.runner.runs[0].argv[0] != "/opt/bin/claude" || e.runner.runs[0].env != nil {
			t.Fatalf("harness %q: record %s, run %+v", h, s.Harness, e.runner.runs[0])
		}
	}
}

// /new ends a Pi session but the same pi process goes on serving the new one. A background run of
// the old session would be refused at its SessionStart (the process is alive elsewhere), after it took
// a slot and a loop turn, so none is scheduled (A-005). The messages wait, and the new session still
// gets its own.
func TestPiResumeSkipsASessionItsLiveProcessNowServesAnother(t *testing.T) {
	e := piResumeEnv(t)
	dir := t.TempDir()
	e.endedPi(100, pi1, dir, piAgentD, "$root")
	r := hookReq(wire.HarnessPi, wire.EventSessionStart, pi2, dir)
	r.Source, r.AgentDir = "clear", piAgentD
	e.hook(110, r) // the same pi process (100) now serves pi2
	e.replyAndRun()
	if n := e.runner.count(); n != 0 {
		t.Fatalf("%d runs for a session whose live process serves another", n)
	}
	e.waitLog("background resume skipped", "its harness process now serves another session")
	if st := e.l.status(&client{pidOK: true}); st.ResumeActive != 0 {
		t.Fatalf("a slot is taken: %+v", st)
	}
	// Once the other session has ended too, the old one is resumable again by a later message.
	e.hook(110, hookReq(wire.HarnessPi, wire.EventSessionEnd, pi2, dir))
	e.deliver(event("$r2", bob, e.clk.Now(), inThread(text("again"), "$root")))
	e.clk.Advance(resumeDelay)
	e.l.deadlines()
	if n := e.runner.count(); n != 1 {
		t.Fatalf("%d runs after the other session ended, want 1", n)
	}
}
