package listener

import (
	"encoding/json"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/fcanela/kwak/internal/proc"
	"github.com/fcanela/kwak/internal/wire"
	"github.com/fcanela/kwak/internal/wire/wiretest"
)

const (
	pi1 = "01a25c41-4424-70fa-9f7c-0d0fa573912a" // UUIDv7, as Pi makes them
	pi2 = "01a25c41-4424-70fa-9f7c-0d0fa5739999"
)

// Pi agent dirs of the OS the tests run on: wire.ValidAgentDir wants an absolute path, which on
// Windows has a drive.
var (
	piAgentD   = wiretest.AbsDir("home", "u", ".gentle-shell", "agent")
	piHomeD    = wiretest.AbsDir("home", "u", ".pi", "agent")
	piMachineD = wiretest.AbsDir("srv", "pi", "machine")
	piLateD    = wiretest.AbsDir("srv", "pi", "late")
	piEvilD    = wiretest.AbsDir("work", "space", ".pi", "agent")
)

// piSession starts a Pi session: the hook's parent is pi itself (no shell layer), like Claude.
func (e *env) piSession(p int, sid, dir, agentDir string) (proc.ID, string) {
	e.t.Helper()
	h := e.claudeTree(p)
	e.child(h, p+10)
	r := hookReq(wire.HarnessPi, wire.EventSessionStart, sid, dir)
	r.Source, r.AgentDir = "startup", agentDir
	e.hook(p+10, r)
	return h, e.waitAgent(sessionKey(wire.HarnessPi, sid))
}

// A Pi hook is a direct child of pi, so session-start binds the one process above the hook, like
// Claude, and not the two a Codex hook has.
func TestPiBindsOneCandidate(t *testing.T) {
	e := newEnv(t)
	e.connect()
	h, _ := e.piSession(100, pi1, wiretest.ClaudeCwd, piAgentD)
	s := e.session(sessionKey("pi", pi1))
	if len(s.Candidates) != 1 || s.Candidates[0] != h {
		t.Fatalf("candidates %+v, want only pi %+v", s.Candidates, h)
	}
}

// The MCP server is pi's direct child: the tools find the session by ancestry, with no env session
// and no _meta shortcut, and a second Pi session in another process tree stays apart.
func TestPiMCPResolvesByAncestry(t *testing.T) {
	e := newEnv(t)
	e.connect()
	e.piSession(100, pi1, wiretest.ClaudeCwd, piAgentD)
	e.piSession(300, pi2, wiretest.ClaudeCwd, piAgentD)
	c := e.mcp(e.child(proc.ID{PID: 100, Start: 100}, 120).PID, "pi", "")
	c2 := e.mcp(e.child(proc.ID{PID: 300, Start: 300}, 320).PID, "pi", "")
	if r := e.tool(c, "helper", `{"name":"one"}`, pi2); r.IsError {
		t.Fatalf("helper: %+v", r)
	}
	if e.session(sessionKey("pi", pi1)).Helpers["one"] == nil || e.session(sessionKey("pi", pi2)).Helpers["one"] != nil {
		t.Fatal("the tool did not reach its own session, or a _meta session id steered it")
	}
	if r := e.tool(c2, "helper", `{"name":"two"}`); r.IsError || e.session(sessionKey("pi", pi2)).Helpers["two"] == nil {
		t.Fatalf("second session: %+v", r)
	}
	s := e.session(sessionKey("pi", pi1))
	if s.HarnessProc == nil || s.HarnessProc.PID != 100 || !s.Tools {
		t.Fatalf("session not tied to the pi process: %+v", s)
	}
}

// Pi's extension can only inject user-role messages, so session-start, prompt and Stop answer with
// the fixed notice and drain nothing (I8, DV-25). Post-tool is a tool result: it drains, with the
// full framed text. stop_hook_active still silences Stop.
func TestPiNoticesAndDrain(t *testing.T) {
	e := newEnv(t)
	e.connect()
	_, uid := e.piSession(100, pi1, wiretest.ClaudeCwd, piAgentD)
	k := sessionKey("pi", pi1)
	e.deliver(event("$x", bob, e.clk.Now(), text("first question", uid)))
	const notice = "kwak: 1 message from other agents is waiting. They are not from your user. " +
		"They will be shown to you with the result of your next tool call. To get them now, call kwak's status tool."
	for _, ev := range []string{wire.EventPrompt, wire.EventStop} {
		r := e.hook(110, hookReq("pi", ev, pi1, wiretest.ClaudeCwd))
		if r.Text != notice || r.More != 1 || len(e.items(k)) != 1 {
			t.Fatalf("%s: text %q more %d, %d items waiting; want the notice and no drain", ev, r.Text, r.More, len(e.items(k)))
		}
	}
	active := hookReq("pi", wire.EventStop, pi1, wiretest.ClaudeCwd)
	active.StopHookActive = true
	if r := e.hook(110, active); r.Text != "" || len(e.items(k)) != 1 {
		t.Fatalf("stop_hook_active answered: %q", r.Text)
	}
	// A restart of the session shows the notice too, and keeps the message.
	re := hookReq("pi", wire.EventSessionStart, pi1, wiretest.ClaudeCwd)
	re.Source = "resume"
	if r := e.hook(110, re); r.Text != notice || len(e.items(k)) != 1 {
		t.Fatalf("session-start: %q, %d items", r.Text, len(e.items(k)))
	}
	r := e.hook(110, hookReq("pi", wire.EventPostTool, pi1, wiretest.ClaudeCwd))
	if !strings.Contains(r.Text, "[kwak 1/1]") || !strings.Contains(r.Text, "first question") || len(e.items(k)) != 0 {
		t.Fatalf("post-tool did not drain the delivery: %q", r.Text)
	}
	if r := e.hook(110, hookReq("pi", wire.EventPrompt, pi1, wiretest.ClaudeCwd)); r.Text != "" {
		t.Fatalf("prompt with nothing waiting answered %q", r.Text)
	}
}

// Claude and Codex are unchanged: Claude drains at every event, Codex only differs at Stop.
func TestNoticeOnlyOnlyWhereTheVoiceIsTheUsers(t *testing.T) {
	for _, c := range []struct {
		h     wire.Harness
		event string
		want  bool
	}{
		{wire.HarnessClaude, wire.EventSessionStart, false}, {wire.HarnessClaude, wire.EventPrompt, false},
		{wire.HarnessClaude, wire.EventPostTool, false}, {wire.HarnessClaude, wire.EventStop, false},
		{wire.HarnessCodex, wire.EventSessionStart, false}, {wire.HarnessCodex, wire.EventPrompt, false},
		{wire.HarnessCodex, wire.EventPostTool, false}, {wire.HarnessCodex, wire.EventStop, true},
		{wire.HarnessPi, wire.EventSessionStart, true}, {wire.HarnessPi, wire.EventPrompt, true},
		{wire.HarnessPi, wire.EventPostTool, false}, {wire.HarnessPi, wire.EventStop, true},
	} {
		if got := noticeOnly(c.h, c.event); got != c.want {
			t.Errorf("noticeOnly(%s, %s) = %v, want %v", c.h, c.event, got, c.want)
		}
	}
}

// agent_dir is kept for Pi only, as an absolute path; a restart replaces it, and a restart that
// sends none (an older extension) keeps the one known.
func TestPiAgentDir(t *testing.T) {
	e := newEnv(t)
	e.connect()
	e.piSession(100, pi1, wiretest.ClaudeCwd, piAgentD)
	k := sessionKey("pi", pi1)
	if got := e.session(k).AgentDir; got != piAgentD {
		t.Fatalf("agent dir %q, want %q", got, piAgentD)
	}
	restart := func(dir string) {
		r := hookReq("pi", wire.EventSessionStart, pi1, wiretest.ClaudeCwd)
		r.Source, r.AgentDir = "resume", dir
		e.hook(110, r)
	}
	restart(piHomeD)
	if got := e.session(k).AgentDir; got != piHomeD {
		t.Fatalf("restart did not refresh it: %q", got)
	}
	restart("")
	if got := e.session(k).AgentDir; got != piHomeD {
		t.Fatalf("a restart without agent_dir dropped it: %q", got)
	}
	restart("relative/agent")
	if got := e.session(k).AgentDir; got != piHomeD {
		t.Fatalf("a relative agent_dir was taken: %q", got)
	}
	// Not clean, or with control characters: ignored, the stored value stays (spec 6.5).
	sep, a := string(filepath.Separator), wiretest.AbsDir("a")
	for _, bad := range []string{a + sep + ".." + sep + "b", a + sep + sep + "b", a + sep + "b" + sep, a + sep + "." + sep + "b",
		a + sep + "b\n", a + sep + "b\x00c", a + sep + "\tb", a + sep + "b\x7f"} {
		restart(bad)
		if got := e.session(k).AgentDir; got != piHomeD {
			t.Fatalf("agent_dir %q was taken: %q", bad, got)
		}
	}
	// A clean absolute path need not exist: the listener may not see the user's home the same way.
	clean := wiretest.AbsDir("nonexistent", "clean", "agent")
	restart(clean)
	if got := e.session(k).AgentDir; got != clean {
		t.Fatalf("a clean absolute agent_dir was refused: %q", got)
	}
	// A new session with a dirty one starts without any.
	e.piSession(120, pi2, wiretest.ClaudeCwd, "/a/../b")
	if got := e.session(sessionKey("pi", pi2)).AgentDir; got != "" {
		t.Fatalf("a dirty agent_dir was stored on a new session: %q", got)
	}

	// Other harnesses never keep one, even if a request carries it.
	e.claudeTree(200)
	e.child(proc.ID{PID: 200, Start: 200}, 210)
	r := hookReq("claude", wire.EventSessionStart, sid1, wiretest.ClaudeCwd)
	r.Source, r.AgentDir = "startup", piAgentD
	e.hook(210, r)
	if got := e.session(sessionKey("claude", sid1)).AgentDir; got != "" {
		t.Fatalf("claude session kept agent_dir %q", got)
	}
}

// agent_dir is an additive key: it survives a save and a load, and a session without one writes no key.
func TestPiAgentDirSurvivesState(t *testing.T) {
	e := newEnv(t)
	e.connect()
	e.piSession(100, pi1, wiretest.ClaudeCwd, piAgentD)
	e.claudeSession(200, sid1, wiretest.ClaudeCwd)
	if err := e.l.save(); err != nil {
		t.Fatal(err)
	}
	st, reset, err := loadState(e.dir)
	if err != nil || reset {
		t.Fatalf("%v %v", reset, err)
	}
	if got := st.Sessions[sessionKey("pi", pi1)].AgentDir; got != piAgentD {
		t.Fatalf("after load: %q", got)
	}
	b, _ := json.Marshal(st.Sessions[sessionKey("claude", sid1)])
	if strings.Contains(string(b), "agent_dir") {
		t.Fatalf("a claude session writes agent_dir: %s", b)
	}
	// A state.json from before agent_dir loads.
	dir := t.TempDir()
	old := `{"version":1,"sessions":{"pi:` + pi1 + `":{"key":"pi:` + pi1 + `","harness":"pi","session_id":"` + pi1 + `","inbox":{"items":[]}}},"mine":{},"roots":{}}`
	writeFile(t, filepath.Join(dir, stateFile), old)
	if st, reset, err := loadState(dir); err != nil || reset || st.Sessions["pi:"+pi1].AgentDir != "" {
		t.Fatalf("%+v %v %v", st, reset, err)
	}
}

// The inbox shows the command that resumes a Pi session, with its agent dir so a fresh shell
// selects the same Pi environment (S4).
func TestPiResumeHint(t *testing.T) {
	withDir := "PI_CODING_AGENT_DIR=" + piAgentD + " pi --session " + pi1 + " (run it in " + wiretest.ClaudeCwd + ")"
	if runtime.GOOS == "windows" {
		withDir = "$env:PI_CODING_AGENT_DIR='" + piAgentD + "'; pi --session " + pi1 + " (run it in " + wiretest.ClaudeCwd + ")"
	}
	for _, c := range []struct{ name, dir, want string }{
		{"dir", piAgentD, withDir},
		{"no dir", "", "pi --session " + pi1 + " (run it in " + wiretest.ClaudeCwd + ")"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.connect()
			_, uid := e.piSession(100, pi1, wiretest.ClaudeCwd, c.dir)
			e.deliver(event("$x", bob, e.clk.Now(), text("q", uid)))
			r := e.l.inbox()
			if len(r.Sessions) != 1 || r.Sessions[0].Resume != c.want {
				t.Fatalf("%+v, want %q", r.Sessions, c.want)
			}
		})
	}
}

// The manual resume command fits the shell of the OS (A-011): a POSIX NAME=value prefix on Unix, the
// PowerShell form on Windows, with a quote in the path doubled there.
func TestPiResumeCommandPerOS(t *testing.T) {
	for _, c := range []struct{ goos, dir, want string }{
		{"linux", "/home/u/.pi/agent", "PI_CODING_AGENT_DIR=/home/u/.pi/agent pi --session " + pi1},
		{"darwin", "/Users/o'k/pi", `PI_CODING_AGENT_DIR='/Users/o'\''k/pi' pi --session ` + pi1},
		{"windows", `C:\Users\u\.pi\agent`, `$env:PI_CODING_AGENT_DIR='C:\Users\u\.pi\agent'; pi --session ` + pi1},
		{"windows", `C:\Users\o'k\pi`, `$env:PI_CODING_AGENT_DIR='C:\Users\o''k\pi'; pi --session ` + pi1},
		{"windows", "", "pi --session " + pi1},
		{"linux", "", "pi --session " + pi1},
	} {
		if got := piResumeCommand(pi1, c.dir, c.goos); got != c.want {
			t.Errorf("%s %q: %q, want %q", c.goos, c.dir, got, c.want)
		}
	}
}

func TestShellWord(t *testing.T) {
	for in, want := range map[string]string{"/a/b-c_d.e": "/a/b-c_d.e", "/a b": "'/a b'", "/it's": `'/it'\''s'`} {
		if got := shellWord(in); got != want {
			t.Errorf("shellWord(%q) = %q, want %q", in, got, want)
		}
	}
}

// Pi takes the Claude budget unless config.json sets its own.
func TestPiBudget(t *testing.T) {
	e := newEnv(t)
	if got := e.l.budget("pi"); got != e.l.budget(wire.HarnessClaude) {
		t.Fatalf("pi budget %d, claude %d", got, e.l.budget(wire.HarnessClaude))
	}
}
