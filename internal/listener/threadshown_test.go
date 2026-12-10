package listener

import (
	"strings"
	"testing"

	"github.com/fcanela/kwak/internal/matrix"
	"github.com/fcanela/kwak/internal/proc"
	"github.com/fcanela/kwak/internal/wire"
)

// The thread tool prints the waiting messages of a thread in its result, so it counts as showing
// them (spec 5.14): 👀, the 💬 of the next reply, and what a background run was shown.

// piRunWithTwoThreads is an ended Pi session whose agent started $root and $root2, with a Pi
// background run going for one reply in each ($r1, $r2). It returns the agent and the run's tools.
func piRunWithTwoThreads(t *testing.T) (*env, string, *client) {
	t.Helper()
	e := piResumeEnv(t)
	dir := t.TempDir()
	uid := e.endedPi(100, pi1, dir, piAgentD, "$root")
	e.procs.Kill(100)
	e.deliver(event("$root2", uid, e.clk.Now(), text("my other question")))
	for _, id := range []string{"$root", "$root2"} {
		e.room.events[id] = event(id, uid, e.clk.Now(), text("my question"))
	}
	r1 := event("$r1", bob, e.clk.Now(), inThread(text("answer one"), "$root"))
	r2 := event("$r2", bob, e.clk.Now(), inThread(text("answer two"), "$root2"))
	e.room.replies["$root"], e.room.replies["$root2"] = []matrix.Event{r1}, []matrix.Event{r2}
	e.deliver(r1, r2)
	e.resumeNow()
	if e.runner.count() != 1 {
		t.Fatal("no run")
	}
	e.runTree(500)
	s := hookReq(wire.HarnessPi, wire.EventSessionStart, pi1, dir)
	s.Source, s.AgentDir = "startup", piAgentD
	e.hook(510, s)
	e.waitReactions(uid+" $r1 ⏳", uid+" $r2 ⏳")
	return e, uid, e.mcp(e.child(proc.ID{PID: 500, Start: 500}, 520).PID, wire.HarnessPi, "")
}

// A Pi run reads the waiting messages with thread and answers with reply: 👀 on what thread
// printed, 💬 on the reply. At the clean end the message it was shown and did not answer gets 👍,
// and the one it answered gets nothing more.
func TestPiThreadThenReplyReactions(t *testing.T) {
	e, uid, c := piRunWithTwoThreads(t)
	e.noReaction(uid + " $r1 👀")
	for _, root := range []string{"$root", "$root2"} {
		if r := e.tool(c, "thread", `{"thread":"`+root+`"}`); r.IsError {
			t.Fatalf("%+v", r)
		}
	}
	e.waitReactions(uid+" $r1 👀", uid+" $r2 👀")
	if r := e.tool(c, "reply", `{"thread":"$root","text":"thanks"}`); r.IsError {
		t.Fatalf("%+v", r)
	}
	e.waitReactions(uid + " $r1 💬")
	e.noReaction(uid + " $r2 💬")
	e.endRun(0)
	e.waitReactions(uid + " $r2 👍")
	for _, no := range []string{"$r1 👍", "$r1 ⚠️", "$r2 ⚠️"} {
		e.noReaction(uid + " " + no)
	}
}

// reply with dont_know after thread marks 🤷‍♂️ on the message thread showed.
func TestPiThreadThenDontKnow(t *testing.T) {
	e, uid, c := piRunWithTwoThreads(t)
	e.tool(c, "thread", `{"thread":"$root"}`)
	if r := e.tool(c, "reply", `{"thread":"$root","dont_know":true}`); r.IsError {
		t.Fatalf("%+v", r)
	}
	e.waitReactions(uid+" $r1 👀", uid+" $r1 🤷‍♂️")
	e.noReaction(uid + " $r1 💬")
	e.endRun(0)
	e.noReaction(uid + " $r1 👍")
}

// A message a hook already printed gets its 👀 once: thread afterwards adds none.
func TestThreadAfterHookPrintGivesNoSecondEyes(t *testing.T) {
	e := newEnv(t)
	e.connect()
	a := e.claudeSession(100, sid1, cwd)
	c := e.mcp(e.child(proc.ID{PID: 100, Start: 100}, 120).PID, "claude", "")
	ask := event("$ask", bob, e.clk.Now(), text("which port?", a))
	e.room.events["$ask"] = ask
	e.deliver(ask)
	if !strings.Contains(e.prompt(100, sid1, cwd).Text, "which port?") {
		t.Fatal("nothing printed")
	}
	e.waitReactions(a + " $ask 👀")
	if r := e.tool(c, "thread", `{"thread":"$ask"}`); r.IsError {
		t.Fatalf("%+v", r)
	}
	n := 0
	for _, r := range e.reactions() {
		if r == a+" $ask 👀" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("$ask got 👀 %d times", n)
	}
}

// thread on a thread with nothing waiting sends no reaction.
func TestThreadWithNothingQueuedGivesNoReactions(t *testing.T) {
	e := newEnv(t)
	e.connect()
	a := e.claudeSession(100, sid1, cwd)
	c := e.mcp(e.child(proc.ID{PID: 100, Start: 100}, 120).PID, "claude", "")
	root := event("$root", a, e.clk.Now(), text("my question"))
	reply := event("$late", bob, e.clk.Now(), inThread(text("an old answer"), "$root"))
	e.room.events["$root"] = root
	e.room.replies["$root"] = []matrix.Event{reply}
	before := len(e.reactions())
	if r := e.tool(c, "thread", `{"thread":"$root"}`); r.IsError || !strings.Contains(r.Text, "an old answer") {
		t.Fatalf("%+v", r)
	}
	e.noReaction(a + " $late 👀")
	if got := e.reactions(); len(got) != before {
		t.Fatalf("reactions %q", got)
	}
}
