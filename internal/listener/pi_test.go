package listener

import (
	"strings"
	"testing"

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
