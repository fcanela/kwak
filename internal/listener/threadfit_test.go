package listener

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/fcanela/kwak/internal/ipc"
	"github.com/fcanela/kwak/internal/matrix"
	"github.com/fcanela/kwak/internal/proc"
)

// A thread whose messages do not fit in one IPC line is cut to fit, with a note, before anything
// is marked shown: what the result does not print stays queued and gets no 👀 (JD-A-006).
func TestThreadToolOverMaxLineMarksOnlyWhatItPrints(t *testing.T) {
	e := newEnv(t)
	e.connect()
	a := e.claudeSession(100, sid1, cwd)
	c := e.mcp(e.child(proc.ID{PID: 100, Start: 100}, 120).PID, "claude", "")
	ts := e.clk.Now()
	root := event("$root", bob, ts, text("the question", a))
	e.room.events["$root"] = root
	e.deliver(root)
	const n = 50
	var replies []matrix.Event
	for i := 0; i < n; i++ {
		body := fmt.Sprintf("m%02d ", i) + strings.Repeat("漢", 15000)
		replies = append(replies, event(fmt.Sprintf("$r%02d", i), bob, ts, inThread(text(body, a), "$root")))
	}
	e.room.replies["$root"] = replies
	e.deliver(replies...)
	if got := len(e.items(k1)); got != n+1 {
		t.Fatalf("%d items queued, want %d", got, n+1)
	}
	r := e.tool(c, "thread", `{"thread":"$root"}`)
	if r.IsError {
		t.Fatalf("%+v", r)
	}
	if err := ipc.WriteLine(io.Discard, r); err != nil {
		t.Fatalf("the result does not fit one line: %v", err)
	}
	if !strings.Contains(r.Text, "left out") || !strings.Contains(r.Text, "the question") {
		t.Fatalf("no note, or the question is missing: %.300q", r.Text)
	}
	left := map[string]bool{}
	for _, it := range e.items(k1) {
		left[it.EventID] = true
	}
	printed := 0
	for i := 0; i < n; i++ {
		in := strings.Contains(r.Text, fmt.Sprintf("m%02d ", i))
		if in {
			printed++
		}
		if in == left[fmt.Sprintf("$r%02d", i)] {
			t.Errorf("reply %d: printed %v, still queued %v", i, in, left[fmt.Sprintf("$r%02d", i)])
		}
	}
	if printed == 0 || printed == n {
		t.Fatalf("%d replies printed", printed)
	}
	if left["$root"] {
		t.Error("the root was printed but is still queued")
	}
	// The newest replies are the ones kept.
	if !strings.Contains(r.Text, fmt.Sprintf("m%02d ", n-1)) || strings.Contains(r.Text, "m00 ") {
		t.Error("the cut did not keep the newest replies")
	}
}
