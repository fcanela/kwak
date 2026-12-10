package listener

import (
	"slices"
	"strings"
	"testing"

	"github.com/fcanela/kwak/internal/wire"
)

// JD-A-001: an unattended Pi run never inherits a relative PI_CODING_AGENT_DIR, which the child
// would resolve in the session's cwd, a folder a hook reports. An approved or machine dir overrides
// the inherited value; an absolute inherited value is left as it is.
func TestPiEnvRefusesARelativeInheritedAgentDir(t *testing.T) {
	for _, c := range []struct {
		name, inherited, machine, session string
		approved                          []string
		want                              []string
		skip                              bool
	}{
		{name: "relative inherited, nothing else", inherited: "pi/agent", skip: true},
		{name: "dot inherited", inherited: ".", skip: true},
		{name: "tilde inherited", inherited: "~/.pi/agent", skip: true},
		{name: "control character inherited", inherited: piMachineD + "\n", skip: true},
		{name: "relative inherited, relative machine dir", inherited: "pi/agent", machine: "x", skip: true},
		{name: "absolute inherited", inherited: piMachineD},
		{name: "unset"},
		{name: "relative inherited, machine dir wins", inherited: "pi/agent", machine: piMachineD, want: []string{"PI_CODING_AGENT_DIR=" + piMachineD}},
		{name: "relative inherited, approved session dir wins", inherited: "pi/agent", session: piAgentD, approved: []string{piAgentD},
			want: []string{"PI_CODING_AGENT_DIR=" + piAgentD}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("PI_CODING_AGENT_DIR", c.inherited)
			for name, responder := range map[string]bool{"resume": false, "responder": true} {
				if responder && c.session != "" {
					continue
				}
				sess := &session{Harness: wire.HarnessPi, Responder: responder, AgentDir: c.session}
				env, why := piEnv(sess, &MachineConfig{PiAgentDir: c.machine, PiAgentDirs: c.approved})
				if c.skip != (why != "") || (c.skip && !strings.Contains(why, "absolute")) || !slices.Equal(env, c.want) {
					t.Errorf("%s: env %q, why %q; want %q, skip %v", name, env, why, c.want, c.skip)
				}
			}
		})
	}
}

// The same refusal stops a background run before it starts, with a log line that names the fix.
func TestPiResumeSkippedForARelativeInheritedAgentDir(t *testing.T) {
	t.Setenv("PI_CODING_AGENT_DIR", "rel/agent")
	e := piResumeEnv(t)
	e.endedPi(100, pi1, t.TempDir(), "", "$root")
	e.replyAndRun()
	if e.runner.count() != 0 {
		t.Fatalf("%d runs with a relative inherited agent dir", e.runner.count())
	}
	e.waitLog("background resume skipped", "rel/agent", "kwak config pi-agent-dir")
}
