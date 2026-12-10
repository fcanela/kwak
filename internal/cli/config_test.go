package cli

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fcanela/kwak/internal/wire/wiretest"
)

// interleave runs first with a second command that starts while first is between reading and
// writing config.json (the configHook seam). A correct kwak serializes them: the second one waits
// for the lock and applies its change to what first wrote, so neither change is lost.
func interleave(t *testing.T, first func(), second func()) {
	t.Helper()
	old := configHook
	defer func() { configHook = old }()
	done := make(chan struct{})
	fired := false
	configHook = func() {
		if fired {
			return
		}
		fired = true
		go func() {
			defer close(done)
			second()
		}()
		// An unlocked second command finishes within this wait; a locked one is still waiting.
		time.Sleep(300 * time.Millisecond)
	}
	first()
	if !fired {
		t.Fatal("the first command never reached the config write")
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the second command did not finish")
	}
}

// Every kwak config command writes only its own change: withdrawing pi_agent_dir while another
// command is saving an unrelated setting loses neither (JD-A-003).
func TestConfigCommandsInterleave(t *testing.T) {
	piDir := wiretest.AbsDir("home", "u", ".pi", "agent")
	others := []struct {
		name    string
		args    []string
		field   string
		want    any
		removed bool
	}{
		{name: "resume-per-hour", args: []string{"resume-per-hour", "9"}, field: "resume_per_hour", want: float64(9)},
		{name: "autostart", args: []string{"autostart", "off"}, field: "listener_autostart", want: false},
		{name: "responder-harness", args: []string{"responder-harness", "pi"}, field: "responder_harness", want: "pi"},
		{name: "responder", args: []string{"responder", "on"}, field: "responder", want: true},
		{name: "check-outgoing", args: []string{"check-outgoing", "off"}, field: "check_outgoing", removed: true},
	}
	withdraw := []string{"pi-agent-dir", "off"}
	for _, o := range others {
		for _, otherFirst := range []bool{true, false} {
			name := o.name + "/withdraw-second"
			if !otherFirst {
				name = o.name + "/withdraw-first"
			}
			t.Run(name, func(t *testing.T) {
				r := newRig(t)
				r.paired()
				if code, _, errs := r.run(r.cli.Config, "", "pi-agent-dir", piDir); code != 0 {
					t.Fatalf("setup: %s", errs)
				}
				run := func(args []string) func() {
					return func() {
						if code, _, errs := r.run(r.cli.Config, "", args...); code != 0 {
							t.Errorf("%v: exit %d: %s", args, code, errs)
						}
					}
				}
				if otherFirst {
					interleave(t, run(o.args), run(withdraw))
				} else {
					interleave(t, run(withdraw), run(o.args))
				}
				m := r.config()
				if v, ok := m["pi_agent_dir"]; ok {
					t.Errorf("withdrawn pi_agent_dir came back: %v", v)
				}
				if m["future_field"] == nil {
					t.Errorf("unknown key lost: %v", m)
				}
				if v, ok := m[o.field]; o.removed && ok {
					t.Errorf("%s = %v, want it removed", o.field, v)
				} else if !o.removed && v != o.want {
					t.Errorf("%s = %v, want %v", o.field, v, o.want)
				}
			})
		}
	}
}

// A re-pair writes only the pairing's own fields: a pi_agent_dir withdrawn while it saves stays
// withdrawn, and the machine settings stay.
func TestConfigWithdrawDuringRepair(t *testing.T) {
	r := newRig(t)
	r.paired()
	if code, _, errs := r.run(r.cli.Config, "", "pi-agent-dir", wiretest.AbsDir("home", "u", ".pi", "agent")); code != 0 {
		t.Fatal(errs)
	}
	interleave(t, func() {
		if code, _, errs := r.pair(); code != 0 {
			t.Errorf("pair: %s", errs)
		}
	}, func() {
		if code, _, errs := r.run(r.cli.Config, "", "pi-agent-dir", "off"); code != 0 {
			t.Errorf("withdraw: %s", errs)
		}
	})
	m := r.config()
	if _, ok := m["pi_agent_dir"]; ok || m["resume_per_hour"] != float64(40) {
		t.Errorf("config after re-pair and withdraw: %v", m)
	}
}

// kwak unpair and the rollback of a first pairing delete config.json under config.json.lock, so a
// writer that is saving at that moment cannot create the file again after the delete (A-006).
func TestConfigDeleteWaitsForWriter(t *testing.T) {
	writer := func(r *rig) func() {
		return func() {
			if code, _, errs := r.run(r.cli.Config, "", "resume-per-hour", "9"); code != 0 {
				t.Errorf("config: exit %d: %s", code, errs)
			}
		}
	}
	t.Run("unpair", func(t *testing.T) {
		r := newRig(t)
		r.paired()
		interleave(t, writer(r), func() {
			if code, out, errs := r.run(r.cli.Unpair, ""); code != 0 {
				t.Errorf("unpair: exit %d: %s%s", code, out, errs)
			}
		})
		if _, err := os.Stat(filepath.Join(r.cfgDir, ConfigFile)); err == nil {
			t.Fatal("config.json is back after unpair")
		}
	})
	t.Run("first pairing rollback", func(t *testing.T) {
		r := newRig(t)
		r.paired()
		interleave(t, writer(r), func() {
			if err := r.cli.restore(r.cfgDir, "owner-key", nil, ""); err != nil {
				t.Errorf("restore: %v", err)
			}
		})
		if _, err := os.Stat(filepath.Join(r.cfgDir, ConfigFile)); err == nil {
			t.Fatal("config.json is back after the rollback")
		}
	})
}

// Restoring an old pairing never creates config.json again once kwak unpair deleted it, and it
// does not put the old key back either.
func TestRestoreDoesNotRecreateUnpairedConfig(t *testing.T) {
	r := newRig(t)
	r.paired()
	old, err := loadConfig(r.cfgDir, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(r.cfgDir, ConfigFile)); err != nil {
		t.Fatal(err)
	}
	r.keys.Delete(old.KeyName())
	if err := r.cli.restore(r.cfgDir, "new-key", old, "kwak_ok_old"); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, err := os.Stat(filepath.Join(r.cfgDir, ConfigFile)); err == nil {
		t.Fatal("restore wrote config.json again")
	}
	if _, err := r.keys.Get(old.KeyName()); err == nil {
		t.Fatal("restore put the old key back")
	}
}
