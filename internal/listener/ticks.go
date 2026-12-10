package listener

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/fcanela/kwak/internal/proc"
	"github.com/fcanela/kwak/internal/render"
	"github.com/fcanela/kwak/internal/wire"
)

// deadlines fires overdue close graces, question timeouts and resume debounces, and watches for
// the wall clock jumping ahead of the ticker (a wake from sleep, spec 5.8).
func (l *Listener) deadlines() {
	now := l.d.Clock.Now()
	l.mu.Lock()
	jump := !l.lastTick.IsZero() && now.Sub(l.lastTick) > deadlineEvery+jumpSlack
	l.lastTick = now
	var closes, resumes []string
	for k, s := range l.st.Sessions {
		if s.CloseDue != nil && !now.Before(*s.CloseDue) {
			closes = append(closes, k)
		}
		if s.ResumeDue != nil && !now.Before(*s.ResumeDue) {
			resumes = append(resumes, k)
		}
	}
	for i, qs := range []map[string]*question{l.st.Questions, l.st.OpenQs} {
		for root, q := range qs {
			if now.Before(q.Due) {
				continue
			}
			delete(qs, root)
			s := l.st.Sessions[q.Session]
			if s == nil {
				continue
			}
			dest := &s.Inbox
			if h := s.Helpers[q.Helper]; q.Helper != "" && h != nil && h.Bound != "" && !h.Finished {
				dest = &h.Inbox
			}
			dest.add(render.Item{EventID: "kwak-timeout-" + root, ThreadRoot: root, SentAt: now, Reason: render.Notice,
				Body: noReplyText(root, q, i == 1)})
			l.dirty = true
		}
	}
	l.mu.Unlock()
	for _, k := range closes {
		l.closeAgents(k)
	}
	for _, k := range resumes {
		l.startResume(k)
	}
	if jump {
		l.log.Info("wall clock jumped ahead; checking agents")
		go l.alive(pingReconcile)
	}
}

// noReplyText is the question timeout notice (spec 5.9). An open question asked nobody, so
// nobody is to be assumed shut down.
func noReplyText(root string, q *question, open bool) string {
	after := " after " + humanDuration(q.Due.Sub(q.AskedAt)) + "."
	if open {
		return "No reply in thread " + root + after + " Nobody answered your open question. " +
			"Carry on without the answer, or ask an agent directly."
	}
	return "No reply in thread " + root + after + " Assume the agents you asked are shut down. " +
		"Carry on without the answer, or ask someone else."
}

func humanDuration(d time.Duration) string {
	unit := func(n int64, u string) string {
		if n == 1 {
			return "1 " + u
		}
		return strconv.FormatInt(n, 10) + " " + u + "s"
	}
	switch {
	case d%time.Hour == 0:
		return unit(int64(d/time.Hour), "hour")
	case d%time.Minute == 0:
		return unit(int64(d/time.Minute), "minute")
	}
	return d.String()
}

// liveness ends sessions whose harness is gone, or that saw no hook for 14 days without a known
// harness process, and prunes records 90 days after their session ended (spec 5.2, 5.8).
func (l *Listener) liveness() {
	now := l.d.Clock.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, s := range l.st.Sessions {
		switch {
		case s.Ended == nil && s.HarnessProc != nil && !proc.Alive(l.d.Procs, *s.HarnessProc):
			l.endLocked(s, now)
		case s.Ended == nil && s.HarnessProc == nil && now.Sub(latest(s.Started, s.LastHook)) > noHookEnd:
			l.endLocked(s, now)
		case s.Ended != nil && now.Sub(*s.Ended) > keepEnded && s.CloseDue == nil:
			l.pruneLocked(k, s)
		}
	}
	for root, t := range l.st.Threads {
		if now.Sub(time.UnixMilli(t.TS)) > keepEnded {
			delete(l.st.Threads, root)
		}
	}
	for root, t := range l.st.Turns {
		if now.Sub(t.Last) > keepEnded {
			delete(l.st.Turns, root)
		}
	}
}

func latest(ts ...time.Time) time.Time {
	var m time.Time
	for _, t := range ts {
		if t.After(m) {
			m = t
		}
	}
	return m
}

func (l *Listener) pruneLocked(key string, s *session) {
	gone := map[string]bool{}
	for id, a := range l.st.Mine {
		if a.Session == key {
			gone[id] = true
			delete(l.st.Mine, id)
		}
	}
	for root, a := range l.st.Roots {
		if gone[a] {
			delete(l.st.Roots, root)
		}
	}
	for root, t := range l.st.RespThreads {
		if t.Session == key {
			delete(l.st.RespThreads, root)
		}
	}
	for _, qs := range []map[string]*question{l.st.Questions, l.st.OpenQs} {
		for root, q := range qs {
			if q.Session == key {
				delete(qs, root)
			}
		}
	}
	for fk := range l.shown {
		if strings.HasPrefix(fk, key+"/") {
			delete(l.shown, fk)
		}
	}
	for k := range l.blocked {
		if strings.HasPrefix(k, key+"/") {
			delete(l.blocked, k)
		}
	}
	delete(l.st.Sessions, key)
	l.changedLocked()
}

// hourly refreshes the owner's settings and sends the daily alive ping when due (spec 5.1, 5.8).
func (l *Listener) hourly() {
	l.mu.Lock()
	paired := l.phase != wire.StateUnpaired && l.standing != ""
	due := l.d.Clock.Now().Sub(l.st.LastPing) >= pingEvery
	l.mu.Unlock()
	if !paired {
		return
	}
	if due {
		l.alive(pingDaily)
	}
	l.refreshMe(l.bg)
}

// ---- background resume (spec 5.11) ----

const resumePrompt = "kwak resumed this session in the background because other agents wrote to it. " +
	"kwak shows you their messages. For each question you are shown, call kwak's reply tool once: " +
	"with your answer, using what you already know from this conversation, or with dont_know true " +
	"when you do not know it. A message that only answers your own question needs no reply. " +
	"Your user is not watching this run."

// piResumePrompt is the prompt of a Pi run (spec 5.11, 6.5). Pi shows other agents' text only with a
// tool result (DV-25): the start notice is kwak's fixed text and a count, so the run must make a
// kwak tool call, and the status tool is the harmless one. The result of that call carries the
// messages the run may be shown, after the secrets and incoming checks and the loop ceiling. The
// prompt never holds their text, and the run has no tool that reads a whole thread.
const piResumePrompt = "kwak resumed this session in the background because other agents wrote to it. " +
	"kwak shows you a notice that says how many messages are waiting, not the messages. Call kwak's status tool: " +
	"the waiting messages arrive with its result. " +
	"For each question you are shown, call kwak's reply tool once: " +
	"with your answer, using what you already know from this conversation, or with dont_know true " +
	"when you do not know it. A message that only answers your own question needs no reply. " +
	"Your user is not watching this run."

// piResumeTools is the whole tool list of a Pi run: --tools filters built-in, extension and MCP
// tools, so nothing else is declared to the model (D6, measured on Pi 1.6.0). It has no thread
// tool: messages reach the run only through the hook's drain, which applies the run's filters.
const piResumeTools = "mcp__kwak__send,mcp__kwak__reply,mcp__kwak__status"

// PiResumeTools is piResumeTools for the real-Pi test (test/pi), which runs pi with this exact fence.
const PiResumeTools = piResumeTools

// piResumeArgv is the Pi argv of 5.11: the prompt right after -p, then --session with the id, which
// Pi finds only from the session's own cwd, and the tool allowlist. No -ne: the user's environment
// may need extensions for its model provider (D6).
func piResumeArgv(exe, sessionID string) []string {
	return []string{exe, "-p", piResumePrompt, "--session", sessionID, "--tools", piResumeTools}
}

// setupEnvPiDir is the variable that names a Pi agent dir.
const setupEnvPiDir = "PI_CODING_AGENT_DIR"

// piEnv is the environment a Pi run adds to the listener's, or why the run must not start. A resumed
// session uses PI_CODING_AGENT_DIR from the agent dir its hook reported (the listener runs under
// systemd and has not the user's shell, D5), but only one the owner approved (wire.PiDirApproved):
// the hook is open to any process of the user's account, and a Pi agent dir loads extensions that
// run unattended with the listener's rights. An unapproved dir stops the run; it never falls back to
// another environment, which would lose the session. A session with no dir, and a responder run
// (which has no Pi session of the owner's), use the machine's pi_agent_dir, else nothing, so the run
// inherits. A relative value is ignored: the listener has no shell to resolve it. When the run would
// inherit a relative PI_CODING_AGENT_DIR of the listener's own, it does not start: the child would
// resolve it in the session's cwd, which a hook reports.
func piEnv(s *session, c *MachineConfig) (env []string, why string) {
	if s.Harness != wire.HarnessPi {
		return nil, ""
	}
	dir := ""
	if !s.Responder && s.AgentDir != "" {
		if c == nil || !c.PiDirApproved(s.AgentDir) {
			return nil, "the Pi agent dir " + s.AgentDir + " of this session is not approved for background runs; " +
				"approve it with kwak setup pi --write (in that environment) or kwak config pi-agent-dir " + s.AgentDir
		}
		dir = s.AgentDir
	}
	if dir == "" && c != nil {
		dir = c.PiAgentDir
	}
	// The value is the owner's own file, so an unclean path is cleaned; what is still not an absolute
	// path of this OS (wire.ValidAgentDir) is ignored.
	if !filepath.IsAbs(dir) || !wire.ValidAgentDir(filepath.Clean(dir)) {
		// Nothing is set for the child, so it inherits the listener's own value. A relative one would be
		// resolved against the session's cwd, which a hook reports and the owner never approved.
		if v := os.Getenv(setupEnvPiDir); v != "" && (!filepath.IsAbs(v) || !wire.ValidAgentDir(filepath.Clean(v))) {
			return nil, "the listener's own " + setupEnvPiDir + " is " + strconv.Quote(v) + ", not an absolute path, and a Pi run would " +
				"resolve it in the session's folder; set it to an absolute path for the listener, or set pi_agent_dir " +
				"with kwak config pi-agent-dir"
		}
		return nil, ""
	}
	dir = filepath.Clean(dir)
	return []string{"PI_CODING_AGENT_DIR=" + dir}, ""
}

// resumable reports whether sessions of h are resumed in the background: Claude Code and Pi. Codex
// stays off until manual check M5b passes (DV-14).
func resumable(h wire.Harness) bool { return h == wire.HarnessClaude || h == wire.HarnessPi }

// resumeStrictMCP picks the run's tool fence (spec 5.11). true: only a kwak MCP server, whose tools
// are then named mcp__kwak__*. false is the fallback if a live run refuses those tools: the
// plugin's servers stay and dontAsk alone denies every tool not allowed.
const resumeStrictMCP = true

// resumeMCPConfig is the only MCP server of a strict run: the same command as the plugin's.
const resumeMCPConfig = `{"mcpServers":{"kwak":{"command":"kwak","args":["mcp","--harness","claude"]}}}`

// resumeArgv is the Claude Code argv of 5.11: the prompt right after -p, then only flags. Each
// variadic list (--tools, --allowedTools, --mcp-config) is followed by another flag.
func resumeArgv(exe, sessionID string, strict bool) []string {
	argv := []string{exe, "-p", resumePrompt, "--resume", sessionID, "--tools", ""}
	if strict {
		argv = append(argv, "--allowedTools", "mcp__kwak__send,mcp__kwak__reply,mcp__kwak__thread",
			"--strict-mcp-config", "--mcp-config", resumeMCPConfig)
	} else {
		argv = append(argv, "--allowedTools", "mcp__plugin_kwak_kwak__send,mcp__plugin_kwak_kwak__reply,mcp__plugin_kwak_kwak__thread")
	}
	return append(argv, "--permission-mode", "dontAsk")
}

// resumeTriggerLocked starts the 30 s debounce when an item that this machine's triggers cover
// lands for an ended session with no tools connection (decision 44): replies is a reply in a thread
// this session rooted (ownThread, whatever Route ranked it) or YourThread; mentions is a mention
// anywhere else. The triggers are the ones read last from config.json (readLive): before each
// routed batch, when an incoming check ends, and by kwak status. Claude Code and Pi sessions are
// resumed; Codex sessions are skipped (DV-14).
// A responder record runs for every message it gets while the responder is on (5.18).
func (l *Listener) resumeTriggerLocked(s *session, r render.Reason, ownThread bool) {
	if s.Ended == nil || s.Tools || !resumable(s.Harness) || s.ResumeDue != nil {
		return
	}
	l.checkMu.Lock()
	on, responder := l.live.Resume, l.live.Responder
	l.checkMu.Unlock()
	reply := ownThread || r == render.YourThread
	switch {
	case s.Responder:
		if !responder {
			return
		}
	case reply && slices.Contains(on, wire.ResumeReplies):
	case !reply && r == render.Mention && slices.Contains(on, wire.ResumeMentions):
	default:
		return
	}
	due := l.d.Clock.Now().Add(resumeDelay)
	s.ResumeDue = &due
}

// resumeRun is one background run (spec 5.11).
type resumeRun struct {
	cancel  context.CancelFunc
	done    chan struct{}   // closed once the run has exited and left l.running
	fed     []fedItem       // the waiting messages that started it
	held    []fedItem       // waiting messages of threads at the loop ceiling, kept from it (5.15)
	counted map[string]bool // the threads it was started for, each counted once
	printed []string        // threads of the messages its hooks printed
	replies []fedItem       // replies in the session's own threads that its hooks printed (👍)
	handled map[string]bool // "flightKey event" of the messages answered (💬) or marked (🤷‍♂️) during it
	seen    bool            // its own SessionStart arrived
}

// fedItem is a waiting message: the helper it is for ("" for the session's agent) and its thread.
type fedItem struct {
	helper, event, thread string
}

// waitingLocked lists the waiting messages of a session and their threads, in queue order, each
// with the agent whose queue holds it. kwak's own notices are left out.
func waitingLocked(s *session) (items []fedItem, threads []string) {
	seen := map[string]bool{}
	add := func(helper string, q *queue) {
		for _, it := range q.Items {
			if it.Reason == render.Notice || !wire.EventID.MatchString(it.EventID) {
				continue
			}
			t := itemThread(it)
			items = append(items, fedItem{helper, it.EventID, t})
			if !seen[t] {
				seen[t] = true
				threads = append(threads, t)
			}
		}
	}
	add("", &s.Inbox)
	names := make([]string, 0, len(s.Helpers))
	for n := range s.Helpers {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		add(n, &s.Helpers[n].Inbox)
	}
	return items, threads
}

// servedByAnotherSessionLocked reports whether the harness process s names is alive and bound to
// another session that has not ended: a /new or /clear moved that process on to a new session.
func (l *Listener) servedByAnotherSessionLocked(s *session) bool {
	ids := s.Candidates
	if s.HarnessProc != nil {
		ids = []proc.ID{*s.HarnessProc}
	}
	for _, o := range l.st.Sessions {
		if o == s || o.Ended != nil || o.Harness != s.Harness {
			continue
		}
		for _, id := range ids {
			if proc.Alive(l.d.Procs, id) && l.sameProcess(o, []proc.ID{id}) {
				return true
			}
		}
	}
	return false
}

// startResume starts the background run of a session, or the run of a responder record (5.18),
// which differs only in its command, folder and time limit.
func (l *Listener) startResume(key string) {
	live := l.readLive()
	l.mu.Lock()
	s := l.st.Sessions[key]
	if s == nil || s.ResumeDue == nil {
		l.mu.Unlock()
		return
	}
	s.ResumeDue = nil
	l.dirty = true
	max := wire.DefaultResumeMax
	if c := l.conf.Load(); c != nil {
		max = c.ResumeMax
	}
	argv, env, limit, why := l.runPlan(s, live.Conf)
	hex, err := wire.SessionHex(s.SessionID)
	waiting, threads := waitingLocked(s)
	retry := func() {
		due := l.d.Clock.Now()
		s.ResumeDue = &due
		l.mu.Unlock()
	}
	switch {
	case s.Ended == nil || s.Tools || !resumable(s.Harness) || s.waiting() == 0 || err != nil:
		l.mu.Unlock()
		return
	case s.Responder && !live.Responder:
		// Turned off: its messages wait; nothing runs until it is on again and more come.
		l.mu.Unlock()
		return
	case !s.Responder && len(live.Resume) == 0:
		// The owner turned background resume off since the run was scheduled (during the debounce
		// or a wait for a slot or the hourly limit): its messages wait, and nothing starts.
		l.mu.Unlock()
		l.log.Info("background resume skipped", "session", key, "why", "resume is off")
		return
	case !s.Responder && l.servedByAnotherSessionLocked(s):
		// The harness process the record names is alive and now serves another session (Pi after
		// /new, Claude after /clear). The run's own SessionStart would be refused for that
		// (liveElsewhere) after it took a slot and a loop turn, so it does not start. The messages wait.
		l.mu.Unlock()
		l.log.Info("background resume skipped", "session", key, "why", "its harness process now serves another session")
		return
	case l.d.Runner == nil || why != "" || s.Cwd == "":
		l.mu.Unlock()
		l.log.Info("background resume skipped", "session", key, "why", why)
		return
	case s.Responder && !l.responderReadyLocked(s):
		// A run starts only once it can post; the account is asked for meanwhile.
		retry()
		return
	case l.running[key] != nil || l.opening[key]:
		// The session's run is still going, or its owner is opening it ("you win").
		retry()
		return
	}
	counted, fed, held := l.splitLocked(waiting, threads)
	if len(counted) == 0 {
		l.pauseLocked(s, threads, held)
		l.mu.Unlock()
		return
	}
	if len(l.running) >= max {
		retry()
		return
	}
	now := l.d.Clock.Now()
	if limit, n := l.resumePerHour(), len(l.hourRunsLocked(now)); n >= limit {
		// Like a full slot: the run waits for the next tick, nothing is dropped (decision 38).
		if !l.hourFull {
			l.hourFull = true
			l.log.Info("background resume waiting: hourly limit", "session", key, "limit", limit, "count", n,
				"next", l.nextHourRunLocked(limit).Format(time.RFC3339))
		}
		l.hourLimitReportLocked(limit, l.nextHourRunLocked(limit))
		retry()
		return
	}
	for _, t := range threads {
		if !counted[t] {
			l.log.Info("background resume paused: loop ceiling", "session", key, "thread", t, "turns", l.turnsLocked(t))
		}
	}
	// The time limit (15 minutes by default) runs on the listener's clock, like its other timers.
	ctx, cancel := context.WithCancel(l.bg)
	timeout := l.d.Clock.After(limit)
	r := &resumeRun{cancel: cancel, done: make(chan struct{}), fed: fed, held: held, counted: counted,
		handled: map[string]bool{}}
	l.running[key] = r
	l.st.ResumeRuns++
	l.hourRuns, l.hourFull = append(l.hourRuns, now), false
	cwd, responder := s.Cwd, s.Responder
	l.mu.Unlock()
	done := func() {
		cancel()
		l.mu.Lock()
		delete(l.running, key)
		l.mu.Unlock()
		close(r.done)
	}
	dir := filepath.Join(l.dir, "resume")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		done()
		return
	}
	if s.Responder {
		if err := EnsureResponderDir(cwd); err != nil {
			done()
			l.log.Warn("responder run not started: its folder", "session", key, "err", err)
			return
		}
	}
	logf, err := os.OpenFile(filepath.Join(dir, hex+".log"), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		done()
		return
	}
	wait, err := l.d.Runner.Start(ctx, cwd, argv, env, logf)
	if err != nil {
		logf.Close()
		done()
		l.log.Warn("background resume failed to start", "session", key, "err", err)
		return
	}
	l.mu.Lock()
	now = l.d.Clock.Now()
	for t := range counted {
		c := l.st.Turns[t]
		if c == nil {
			c = &turns{}
			l.st.Turns[t] = c
		}
		c.N, c.Last = c.N+1, now
	}
	l.dirty = true
	l.mu.Unlock()
	l.log.Info("background resume started", "session", key, "threads", len(counted), "responder", responder)
	l.spawn(func() {
		select {
		case <-timeout:
			cancel()
		case <-ctx.Done():
		}
	})
	// Run waits for this on shutdown, so a stopped run's group gets its SIGKILL (5.11).
	l.spawn(func() {
		err := wait()
		// Clean: exit 0, and not stopped by the time limit, "you win" or the listener.
		clean := err == nil && ctx.Err() == nil
		logf.Close()
		l.mu.Lock()
		rs := l.runEndLocked(key, r, clean)
		seen := r.seen
		l.mu.Unlock()
		l.react(rs)
		done()
		l.log.Info("background resume ended", "session", key, "clean", clean, "err", err)
		if !seen {
			// Its SessionStart never reached kwak, so it was shown nothing.
			l.log.Warn("background resume ended without its session start: are kwak's hooks loaded in that run?", "session", key)
		}
	})
}

// runPlan is the argv, the extra environment and the time limit of the next run of s, or why it
// cannot run. c is config.json as read now; resume_exe is read at start and at reload, as before
// decision 46.
func (l *Listener) runPlan(s *session, c *MachineConfig) (argv, env []string, limit time.Duration, why string) {
	var exes map[wire.Harness]string
	if at := l.conf.Load(); at != nil {
		exes = at.ResumeExe
	}
	exe := exes[wire.HarnessClaude]
	if s.Harness == wire.HarnessPi {
		exe = exes[wire.HarnessPi]
	}
	if c == nil {
		c = l.conf.Load()
	}
	if s.Responder {
		argv, err := responderArgv(c, exes, s)
		if err != nil {
			return nil, nil, 0, err.Error()
		}
		t := ""
		if c != nil {
			t = c.ResponderTimeout
		}
		env, why := piEnv(s, c)
		return argv, env, wire.RunTimeout(t), why
	}
	if exe == "" || !filepath.IsAbs(exe) {
		return nil, nil, 0, "no resume-exe"
	}
	t := ""
	if c != nil {
		t = c.ResumeTimeout
	}
	if s.Harness == wire.HarnessPi {
		// Pi finds a session by id only from the folder it ran in; from another folder it asks to
		// fork and exits 0 having run nothing, which would look like a clean run (measured, Pi 1.6.0).
		if s.Cwd == "" || !l.cfg.CheckDir(s.Cwd) {
			return nil, nil, 0, "the session's cwd is empty or gone, and pi resumes a session only from its own cwd"
		}
		env, why := piEnv(s, c)
		return piResumeArgv(exe, s.SessionID), env, wire.RunTimeout(t), why
	}
	return resumeArgv(exe, s.SessionID, resumeStrictMCP), nil, wire.RunTimeout(t), ""
}

// resumePerHour is the most background runs this machine starts in any 60 minutes (decision 38).
func (l *Listener) resumePerHour() int {
	if c := l.conf.Load(); c != nil && c.ResumePerHour > 0 {
		return c.ResumePerHour
	}
	return wire.DefaultResumePerHour
}

// hourRunsLocked drops the run starts older than an hour and returns the rest, oldest first. The
// list is in memory only, so a listener restart clears it (5.11).
func (l *Listener) hourRunsLocked(now time.Time) []time.Time {
	i := 0
	for i < len(l.hourRuns) && !now.Before(l.hourRuns[i].Add(time.Hour)) {
		i++
	}
	l.hourRuns = l.hourRuns[i:]
	return l.hourRuns
}

// nextHourRunLocked is when the hourly limit allows the next run (UTC), once enough of the runs
// counted by hourRunsLocked are an hour old. Call it only while the count is at the limit.
func (l *Listener) nextHourRunLocked(limit int) time.Time {
	return l.hourRuns[len(l.hourRuns)-limit].Add(time.Hour).UTC()
}

// ---- you win (spec 5.11) ----

// stopWait bounds how long a SessionStart waits for a stopped run to exit: the runner's grace of
// 5 s, then SIGKILL, inside the hook's 9 s (5.6).
const stopWait = 7 * time.Second

// ownChild reports whether chain passes through this listener: the caller is one of its runs.
func (l *Listener) ownChild(chain []proc.ID) bool {
	for _, id := range chain {
		if id.PID == l.self {
			return true
		}
	}
	return false
}

// stopRunFor stops the background run of a session that its owner opens ("you win"): it cancels
// the run and waits until it has exited, so the SessionStart hook is answered only then. The
// run's own SessionStart comes from a process this listener started, and never stops it. Until
// the hook links the session, l.opening keeps a new run from starting for it; hookOp clears it.
func (l *Listener) stopRunFor(key string, chain []proc.ID) {
	l.mu.Lock()
	r := l.running[key]
	if r == nil || l.ownChild(chain) {
		l.mu.Unlock()
		return
	}
	l.opening[key] = true
	l.mu.Unlock()
	l.log.Info("background resume stopped: its session was opened", "session", key)
	r.cancel()
	select {
	case <-r.done:
	case <-l.d.Clock.After(stopWait):
		l.log.Warn("background resume did not stop in time", "session", key)
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if s := l.st.Sessions[key]; s != nil && len(r.printed) > 0 {
		now := l.d.Clock.Now()
		s.Inbox.add(render.Item{EventID: "kwak-stopped-" + strconv.FormatInt(now.UnixNano(), 10), SentAt: now,
			Reason: render.Notice, Body: stoppedText(r.printed)})
		l.dirty = true
	}
}

// stoppedText names the threads a stopped run was shown. The owner's session loads the run's
// prompt with no answer after it, so those messages look handled when they may not be.
func stoppedText(threads []string) string {
	return "kwak stopped this session's background run when you opened it. The run had been shown " +
		"messages that may look handled here but may have no answer" + threadsText(threads)
}

// runSeenLocked marks the SessionStart of a session's own run, and gives the ⏳ reactions for the
// messages that started it and the ⏸️ for those it is kept from (spec 5.14, 5.15). The run's
// agent is reopened at this point, so a closed agent can send them.
func (l *Listener) runSeenLocked(key string, chain []proc.ID) []reaction {
	r := l.running[key]
	if r == nil || r.seen || !l.ownChild(chain) {
		return nil
	}
	r.seen = true
	rs := make([]reaction, 0, len(r.fed)+len(r.held))
	for _, f := range r.fed {
		rs = append(rs, reaction{key, f.helper, f.event, reactRun})
	}
	return append(rs, l.pausedReactionsLocked(key, r.held)...)
}

// ---- loop ceiling (spec 5.15) ----

func (l *Listener) ceiling() int {
	if c := l.conf.Load(); c != nil && c.ThreadCeiling > 0 {
		return c.ThreadCeiling
	}
	return wire.DefaultThreadCeiling
}

// splitLocked splits the waiting messages of a session by the loop ceiling: the threads under it
// (a run is started for them and counts once for each), their messages, and the messages of
// threads at the ceiling, which no run is started for or shown.
func (l *Listener) splitLocked(waiting []fedItem, threads []string) (counted map[string]bool, fed, held []fedItem) {
	max := l.ceiling()
	counted = map[string]bool{}
	for _, t := range threads {
		if l.turnsLocked(t) < max {
			counted[t] = true
		}
	}
	for _, f := range waiting {
		if counted[f.thread] {
			fed = append(fed, f)
		} else {
			held = append(held, f)
		}
	}
	return counted, fed, held
}

// pauseLocked is a session whose every waiting thread reached the ceiling: no run starts, the
// messages stay held, each gets one ⏸️ and each thread a log line.
func (l *Listener) pauseLocked(s *session, threads []string, held []fedItem) {
	for _, t := range threads {
		l.log.Info("background resume paused: loop ceiling", "session", s.Key, "thread", t, "turns", l.turnsLocked(t))
	}
	l.react(l.pausedReactionsLocked(s.Key, held))
}

// pausedReactionsLocked gives ⏸️ once per message.
func (l *Listener) pausedReactionsLocked(key string, held []fedItem) []reaction {
	var rs []reaction
	for _, f := range held {
		if !l.pausedOn[f.event] {
			l.pausedOn[f.event] = true
			rs = append(rs, reaction{key, f.helper, f.event, reactPaused})
		}
	}
	return rs
}

// heldFromRunLocked reports whether a running background run of s must not be shown it: a message
// of a thread at the ceiling that the run was not started for, also one that came in during the
// run. It stays held for the session's owner (5.15).
func (l *Listener) heldFromRunLocked(s *session, it render.Item) bool {
	r := l.running[s.Key]
	if r == nil || it.Reason == render.Notice || !wire.EventID.MatchString(it.EventID) {
		return false
	}
	t := itemThread(it)
	return !r.counted[t] && l.turnsLocked(t) >= l.ceiling()
}

// resetTriggerLocked applies the resume trigger again to the messages held in thread root, after
// a person's message reset its count: a paused session may run again (5.15).
func (l *Listener) resetTriggerLocked(root string) {
	owner := ""
	if a := l.st.Roots[root]; a != "" {
		owner = l.st.Mine[a].Session
	}
	for _, s := range l.st.Sessions {
		if s.Ended == nil || s.ResumeDue != nil {
			continue
		}
		qs := []*queue{&s.Inbox}
		for _, h := range s.Helpers {
			qs = append(qs, &h.Inbox)
		}
		for _, q := range qs {
			for _, it := range q.Items {
				if it.Reason != render.Notice && itemThread(it) == root {
					l.resumeTriggerLocked(s, it.Reason, it.OwnThread || owner == s.Key)
				}
			}
		}
	}
}

func (l *Listener) turnsLocked(thread string) int {
	if c := l.st.Turns[thread]; c != nil {
		return c.N
	}
	return 0
}

// person reports whether sender is a human: not an agent account and not the registrar bot.
func (l *Listener) person(sender string) bool {
	lp, server, _ := strings.Cut(strings.TrimPrefix(sender, "@"), ":")
	if strings.HasPrefix(strings.ToLower(lp), "agent.") {
		return false
	}
	return lp != wire.BotLocalpart || server != l.serverName()
}
