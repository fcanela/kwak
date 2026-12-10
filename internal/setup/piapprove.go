package setup

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/fcanela/kwak/internal/atomicfile"
	"github.com/fcanela/kwak/internal/ipc"
	"github.com/fcanela/kwak/internal/wire"
)

const piDirsKey = "pi_agent_dirs"

// approveHook runs under the lock before config.json is read. Tests use it as a seam.
var approveHook = func() {}

// approvePiDir records, or with add false drops, the Pi environment e.piDir in config.json's
// pi_agent_dirs. The owner runs kwak setup pi in their own terminal, so this is the owner's
// approval that the listener may run Pi unattended with this PI_CODING_AGENT_DIR, which loads
// extensions that run with the listener's rights (spec 5.11, 6.5). It edits that one key and keeps
// every other key as it is. A machine that is not paired has no config.json: kwak says so and
// leaves it, and kwak config pi-agent-dir approves a dir after pairing.
func approvePiDir(w io.Writer, e env, add bool) error {
	if e.configDir == nil {
		return nil
	}
	dir, err := e.configDir()
	if err != nil {
		return err
	}
	abs, err := filepath.Abs(e.piDir)
	if err != nil || !wire.ValidAgentDir(abs) {
		return fmt.Errorf("the Pi dir %q cannot be approved for background runs", e.piDir)
	}
	path := filepath.Join(dir, "config.json")
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		if add {
			fmt.Fprintf(w, "kwak is not paired yet, so %s is not approved for background runs. Run kwak setup pi --write again after pairing.\n", abs)
		}
		return nil
	}
	// Read, change and write under one lock, so concurrent setup commands and kwak config saves
	// cannot restore an approval that was withdrawn in between.
	release, err := ipc.LockWait(path+".lock", 5*time.Second)
	if err != nil {
		return err
	}
	defer release()
	approveHook()
	doc, _, err := loadConfigDoc(e)
	if err != nil {
		return err
	}
	if doc == nil {
		if add {
			fmt.Fprintf(w, "kwak is not paired yet, so %s is not approved for background runs. Run kwak setup pi --write again after pairing.\n", abs)
		}
		return nil
	}
	var dirs []string
	if raw, ok := doc[piDirsKey]; ok {
		if err := json.Unmarshal(raw, &dirs); err != nil {
			return fmt.Errorf("%s: %s: %w", path, piDirsKey, err)
		}
	}
	has := slices.Contains(dirs, abs)
	switch {
	case add && !has:
		dirs = append(dirs, abs)
	case !add && has:
		dirs = slices.DeleteFunc(dirs, func(d string) bool { return d == abs })
	default:
		if add {
			fmt.Fprintf(w, "%s is already approved for background runs.\n", abs)
		} else {
			fmt.Fprint(w, stillApprovedNote(doc, abs))
		}
		return nil
	}
	if len(dirs) == 0 {
		delete(doc, piDirsKey)
	} else if doc[piDirsKey], err = json.Marshal(dirs); err != nil {
		return err
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	if err := atomicfile.Write(path, append(out, '\n'), 0o600); err != nil {
		return err
	}
	if add {
		fmt.Fprintf(w, "Approved %s for background runs of Pi sessions.\n", abs)
	} else {
		if note := stillApprovedNote(doc, abs); note != "" {
			fmt.Fprintf(w, "Removed %s from pi_agent_dirs.\n%s", abs, note)
		} else {
			fmt.Fprintf(w, "Withdrew the approval of %s for background runs.\n", abs)
		}
	}
	return nil
}

// stillApprovedNote says so when pi_agent_dir also approves abs: wire.PiDirApproved accepts it
// through that key, so withdrawing it from pi_agent_dirs alone does not stop background runs.
func stillApprovedNote(doc map[string]json.RawMessage, abs string) string {
	var one string
	if raw, ok := doc["pi_agent_dir"]; ok && json.Unmarshal(raw, &one) == nil && one != "" && filepath.Clean(one) == abs {
		return fmt.Sprintf("%s is still approved for background runs through pi_agent_dir. To withdraw that too, run kwak config pi-agent-dir off.\n", abs)
	}
	return ""
}

// loadConfigDoc reads config.json as a JSON object. It returns a nil doc when there is no config
// (or no way to find it): the machine is not paired. A file that holds anything but an object, or
// is from a newer kwak, is an error, so --write can stop before it changes any Pi file.
func loadConfigDoc(e env) (map[string]json.RawMessage, string, error) {
	if e.configDir == nil {
		return nil, "", nil
	}
	dir, err := e.configDir()
	if err != nil {
		return nil, "", err
	}
	path := filepath.Join(dir, "config.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, path, nil
	}
	if err != nil {
		return nil, path, err
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, path, fmt.Errorf("%s: %w", path, err)
	}
	if doc == nil {
		return nil, path, fmt.Errorf("%s must hold a JSON object, not null", path)
	}
	var version int
	if v, ok := doc["version"]; ok && json.Unmarshal(v, &version) == nil && version > wire.ConfigVersion {
		return nil, path, fmt.Errorf("%s is from a newer kwak", path)
	}
	return doc, path, nil
}
