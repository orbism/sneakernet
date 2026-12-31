// Package ui is the amber console.
package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/orbism/sneakernet/internal/config"
	"github.com/orbism/sneakernet/internal/copier"
	"github.com/orbism/sneakernet/internal/fsys"
	"github.com/orbism/sneakernet/internal/hosts"
)

const (
	onHosts = iota
	onLocal
	onRemote
)

type app struct {
	version string
	home    string
	cfg     config.Config
	th      theme
	send    func(tea.Msg)
	w, h    int

	hosts   []hosts.Host
	hostCur int
	focus   int
	local   pane
	remote  pane

	conn    *fsys.Conn
	host    hosts.Host
	dialing string
	dialSeq int

	log     []string
	ask     *question
	waiting *conflictMsg // shown once nothing else has the keyboard
	line    *prompt
	form    *form
	setup   *setup
	help    bool
	leaving bool
	began   time.Time // the intro is on until this is zero again

	queue []job
	job   *running
	walk  stroll
}

// question takes one key. Esc is always the harmless answer.
type question struct {
	lines []string
	keys  map[string]func() tea.Cmd
	at    time.Time // set when it came up by itself; keys typed just then were meant for something else
}

type prompt struct {
	label  string
	in     textinput.Model
	ok     func(string) tea.Cmd
	change func(string)

	complete completer // nil when tab has nothing to offer
	hint     string    // the choices, after tab
}

type job struct {
	copier.Job
	verb, dest string
}

type running struct {
	job
	prog   copier.Progress
	cancel context.CancelFunc
	rate   float64
	last   int64
	at     time.Time // of the last speed reading
	began  time.Time
}

type (
	listedMsg struct {
		side, seq  int
		dir, focus string
		es         []entry
		err        error
	}
	dialedMsg struct {
		seq  int
		h    hosts.Host
		conn *fsys.Conn
		dir  string
		err  error
		tty  bool
	}
	lostMsg     struct{ conn *fsys.Conn }
	conflictMsg struct {
		c     copier.Conflict
		reply chan answer
	}
	answer struct {
		act copier.Action
		all bool
	}
	doneMsg struct {
		j   *running
		res copier.Result
	}
	tickMsg struct{}
	quitMsg struct{}
	didMsg  struct {
		side        int
		text, focus string
		err         error
	}
)

// Run shows the interface until the person quits. target may name a host or be an address.
func Run(version, target string, forceSetup bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	cfg, found, err := config.Load()
	if err != nil {
		return err
	}
	a := newApp(version, home, cfg)
	if !found || forceSetup {
		a.setup = newSetup(a, !found)
	}
	a.reloadHosts()
	if target != "" {
		h, err := a.find(target)
		if err != nil {
			return err
		}
		a.host = h
	}
	p := tea.NewProgram(a, tea.WithAltScreen())
	a.send, a.began = p.Send, time.Now()
	_, err = p.Run()
	if a.conn != nil {
		a.conn.Close()
	}
	return err
}

func newApp(version, home string, cfg config.Config) *app {
	a := &app{version: version, home: home, cfg: cfg, th: amber, focus: onLocal, send: func(tea.Msg) {}}
	a.local.fs = fsys.Local{}
	a.local.dir, _ = os.Getwd()
	if cfg.LocalStart != "" {
		if fi, err := os.Stat(hosts.Expand(cfg.LocalStart, home)); err == nil && fi.IsDir() {
			a.local.dir = hosts.Expand(cfg.LocalStart, home)
		}
	}
	return a
}

func (a *app) reloadHosts() {
	hidden := map[string]bool{}
	for _, n := range a.cfg.Hidden {
		hidden[n] = true
	}
	a.hosts = append([]hosts.Host(nil), a.cfg.Saved...)
	found, problems := hosts.LoadAll(a.cfg.Sources, a.home)
	for _, err := range problems {
		a.say("%v", err)
	}
	for _, h := range found {
		if !hidden[h.Name] && !a.known(h.Name) {
			a.hosts = append(a.hosts, h)
		}
	}
	a.hostCur = min(a.hostCur, len(a.hosts))
}

func (a *app) known(name string) bool {
	for _, h := range a.hosts {
		if h.Name == name {
			return true
		}
	}
	return false
}

func (a *app) find(target string) (hosts.Host, error) {
	for _, h := range a.hosts {
		if h.Name == target {
			return h, nil
		}
	}
	return hosts.FromAddress(target, "", "", a.home)
}

func (a *app) say(f string, v ...any) {
	s := clean(strings.ReplaceAll(fmt.Sprintf(f, v...), "\n", " "))
	a.log = append(a.log, time.Now().Format("15:04:05")+"  "+s)
	if len(a.log) > 200 {
		a.log = a.log[100:]
	}
}

func (a *app) Init() tea.Cmd {
	cmds := []tea.Cmd{a.open(onLocal, a.local.dir, "")}
	if !a.began.IsZero() {
		cmds = append(cmds, introTick())
	}
	if a.setup == nil && a.host.Dest != "" {
		cmds = append(cmds, a.connect(a.host))
	}
	return tea.Batch(cmds...)
}

func (a *app) side(n int) *pane {
	if n == onRemote {
		return &a.remote
	}
	return &a.local
}

// open lists a folder in the background and shows it when it arrives.
func (a *app) open(side int, dir, focus string) tea.Cmd {
	p := a.side(side)
	if p.fs == nil {
		return nil
	}
	p.seq++
	seq, f := p.seq, p.fs
	return func() tea.Msg {
		es, err := list(f, dir)
		return listedMsg{side, seq, dir, focus, es, err}
	}
}

func (a *app) refresh(side int) tea.Cmd { return a.open(side, a.side(side).dir, "") }

// ---- connecting

func (a *app) connect(h hosts.Host) tea.Cmd {
	if a.job != nil {
		a.say("Still copying. Wait for it to finish, or press x to stop it.")
		return nil
	}
	a.dialSeq++
	a.dialing = h.Name
	seq := a.dialSeq
	a.say("Connecting to %s", h.Name)
	return func() tea.Msg { return dial(seq, h, nil) }
}

func dial(seq int, h hosts.Host, tty io.Writer) dialedMsg {
	m := dialedMsg{seq: seq, h: h, tty: tty != nil}
	if m.conn, m.err = fsys.Dial(h, tty); m.err != nil {
		return m
	}
	m.dir, m.err = m.conn.RealPath(remoteHome(h.Start))
	if m.err == nil && h.Start != "" {
		if fi, err := m.conn.Stat(m.dir); err != nil || !fi.IsDir() {
			m.dir, m.err = m.conn.RealPath(".")
		}
	}
	if m.err != nil {
		m.conn.Close()
	}
	return m
}

// remoteHome writes ~/x the way sftp wants it, since sessions start in the home folder.
func remoteHome(p string) string {
	if p == "" || p == "~" {
		return "."
	}
	return strings.TrimPrefix(p, "~/")
}

// asker hands the terminal to ssh so it can ask for a password or about a new host.
type asker struct {
	seq int
	h   hosts.Host
	out dialedMsg
}

func (k *asker) SetStdin(io.Reader)  {}
func (k *asker) SetStdout(io.Writer) {}
func (k *asker) SetStderr(io.Writer) {}
func (k *asker) Run() error {
	fmt.Fprintf(os.Stderr, "\nssh needs an answer to connect to %s. Ctrl-C goes back.\n\n", clean(k.h.Name))
	k.out = dial(k.seq, k.h, os.Stderr)
	return nil
}

func (a *app) dialed(m dialedMsg) tea.Cmd {
	if m.seq != a.dialSeq || a.job != nil {
		if m.err == nil {
			go m.conn.Close()
		}
		return nil
	}
	if errors.Is(m.err, fsys.ErrNeedsYou) {
		a.began = time.Time{} // ssh needs the screen now
		if !m.tty {
			k := &asker{seq: m.seq, h: m.h}
			return tea.Exec(k, func(error) tea.Msg { return k.out })
		}
		m.err = errors.New("login refused")
	}
	a.dialing = ""
	if m.err != nil {
		a.say("%s: %v", m.h.Name, m.err)
		return nil
	}
	if a.conn != nil {
		go a.conn.Close()
	}
	a.conn, a.host = m.conn, m.h
	a.remote = pane{fs: m.conn, hidden: a.remote.hidden, seq: a.remote.seq}
	a.focus = onLocal
	a.say("Connected to %s, %s", m.h.Name, m.h.Address())
	return tea.Batch(a.open(onRemote, m.dir, ""), tick(), func() tea.Msg {
		<-m.conn.Done()
		return lostMsg{m.conn}
	})
}

// ---- copying

func (a *app) copy(from int, items []entry) tea.Cmd {
	src, dst := a.side(from), a.side(onLocal+onRemote-from)
	if a.conn == nil {
		a.say("Not connected. Press h and choose a host.")
		return nil
	}
	if len(items) == 0 {
		a.say("Nothing to copy. Move to a file, or mark some with space.")
		return nil
	}
	j := job{verb: "Sending", dest: a.host.Name}
	if from == onRemote {
		j.verb, j.dest = "Getting", "this machine"
	}
	j.Src, j.Dst, j.Dir = src.fs, dst.fs, dst.dir
	for _, e := range items {
		j.Items = append(j.Items, src.fs.Join(src.dir, e.name))
	}
	src.marks = nil
	a.queue = append(a.queue, j)
	if a.job != nil {
		a.say("Queued %s", count(len(items), "item"))
		return nil
	}
	return a.next()
}

func (a *app) next() tea.Cmd {
	if len(a.queue) == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &running{job: a.queue[0], cancel: cancel, at: time.Now(), began: time.Now()}
	a.queue = a.queue[1:]
	a.job = r
	rule := map[string]copier.Action{config.Skip: copier.Skip, config.KeepBoth: copier.KeepBoth}
	settled, fixed := rule[a.cfg.OnExists]
	send := a.send
	r.OnExists = func(c copier.Conflict) copier.Action {
		if fixed {
			return settled
		}
		m := conflictMsg{c, make(chan answer, 1)}
		send(m)
		select {
		case ans := <-m.reply:
			settled, fixed = ans.act, ans.all
			return ans.act
		case <-ctx.Done():
			return copier.Stop
		}
	}
	return tea.Batch(tick(), func() tea.Msg {
		defer cancel()
		return doneMsg{r, r.Run(ctx, &r.prog)}
	})
}

func (a *app) conflict(m conflictMsg) {
	where := a.host.Name
	if a.job != nil && a.job.verb == "Getting" {
		where = "this machine"
	}
	row := func(who string, size_ int64, t time.Time) string {
		return fmt.Sprintf("  %-9s %8s   %s", who, size(size_), t.Format("Jan 02 2006 15:04"))
	}
	pick := func(act copier.Action, all bool) func() tea.Cmd {
		return func() tea.Cmd { m.reply <- answer{act, all}; return nil }
	}
	hint := "s skip   k keep both   r replace   x stop all"
	keys := map[string]func() tea.Cmd{
		"s": pick(copier.Skip, false), "enter": pick(copier.Skip, false), "esc": pick(copier.Skip, false),
		"k": pick(copier.KeepBoth, false), "r": pick(copier.Replace, false), "x": pick(copier.Stop, false),
	}
	if m.c.Left > 0 {
		hint += "   Capital letter: same for the rest"
		keys["S"], keys["K"], keys["R"] = pick(copier.Skip, true), pick(copier.KeepBoth, true), pick(copier.Replace, true)
	}
	a.ask = &question{keys: keys, at: time.Now(), lines: []string{
		m.c.Name + " is already on " + where + ". Replacing cannot be undone.",
		row("New", m.c.Src.Size(), m.c.Src.ModTime()), row("Existing", m.c.Dst.Size(), m.c.Dst.ModTime()), hint}}
}

func (a *app) done(m doneMsg) tea.Cmd {
	r := m.res
	verb := map[string]string{"Sending": "Sent", "Getting": "Got"}[m.j.verb]
	s := fmt.Sprintf("%s %s, %s", verb, count(r.Files, "file"), size(r.Done))
	if r.Skipped > 0 {
		s += fmt.Sprintf(", skipped %d", r.Skipped)
	}
	if n := len(r.Problems); n > 0 {
		s += fmt.Sprintf(", %d NOT copied", n)
	}
	for i, p := range r.Problems {
		if i == 20 {
			a.say("... and %d more", len(r.Problems)-i)
			break
		}
		a.say("Not copied: %s", p)
	}
	a.job, a.waiting = nil, nil
	switch {
	case errors.Is(r.Err, context.Canceled):
		s = "Stopped. " + s
		if n := len(a.queue); n > 0 {
			s += fmt.Sprintf(", dropped %d queued", n)
		}
		a.queue = nil
	case r.Err != nil:
		s = "Stopped, " + r.Err.Error() + ". " + s
		a.queue = nil
	}
	a.say("%s", s)
	if a.leaving {
		return tea.Quit
	}
	return tea.Batch(a.next(), a.refresh(onLocal), a.refresh(onRemote))
}

func (a *app) quit() tea.Cmd {
	if a.leaving || a.job == nil {
		return tea.Quit
	}
	a.ask = &question{
		lines: []string{"A copy is still running. Stop it and quit?", "", "The file in progress is dropped. Finished files stay.", "y quit   n keep going"},
		keys: map[string]func() tea.Cmd{"y": func() tea.Cmd {
			a.leaving = true
			a.job.cancelIfRunning()
			return tea.Tick(5*time.Second, func(time.Time) tea.Msg { return quitMsg{} })
		}},
	}
	return nil
}

func (r *running) cancelIfRunning() {
	if r != nil {
		r.cancel()
	}
}

func tick() tea.Cmd {
	return tea.Tick(200*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

// ---- file jobs that are not copies

func (a *app) do(side int, text, focus string, f func() error) tea.Cmd {
	return func() tea.Msg { return didMsg{side, text, focus, f()} }
}

func (a *app) mkdir(name string) tea.Cmd {
	p := a.side(a.focus)
	if !copier.SafeName(name) {
		a.say("That name will not work")
		return nil
	}
	f, full := p.fs, p.fs.Join(p.dir, name)
	return a.do(a.focus, "Made folder "+name, name, func() error { return f.Mkdir(full) })
}

func (a *app) rename() tea.Cmd {
	p := a.side(a.focus)
	e, ok := p.current()
	if !ok {
		return nil
	}
	side, f, dir := a.focus, p.fs, p.dir
	return a.prompt("rename to", e.name, func(name string) tea.Cmd {
		if name == e.name {
			return nil
		}
		if !copier.SafeName(name) {
			a.say("That name will not work")
			return nil
		}
		return a.do(side, "Renamed "+e.name+" to "+name, name, func() error { return f.Move(f.Join(dir, e.name), f.Join(dir, name)) })
	})
}

func (a *app) remove() {
	p := a.side(a.focus)
	es := p.picked()
	if len(es) == 0 {
		return
	}
	where, side, f, dir := "this machine", a.focus, p.fs, p.dir
	if side == onRemote {
		where = a.host.Name
	}
	var names []string
	folders := 0
	for _, e := range es {
		n := e.name
		if e.dir {
			n += "/"
			folders++
		}
		names = append(names, n)
	}
	what := "Delete " + names[0]
	if len(es) > 1 {
		what = "Delete " + count(len(es), "item")
	}
	warn := "This cannot be undone."
	if folders > 0 {
		warn = "This cannot be undone. Folders go with everything inside them."
	}
	a.ask = &question{
		lines: []string{what + " from " + where + "?", "  " + strings.Join(names, "  "), warn, "y delete   n keep"},
		keys: map[string]func() tea.Cmd{"y": func() tea.Cmd {
			p.marks = nil
			return a.do(side, "Deleted "+strings.TrimPrefix(what, "Delete ")+" from "+where, "", func() error {
				var errs []error
				for _, e := range es {
					if err := f.RemoveAll(f.Join(dir, e.name)); err != nil {
						errs = append(errs, fmt.Errorf("%s: %w", e.name, err))
					}
				}
				return errors.Join(errs...)
			})
		}},
	}
}

// ---- typing

func (a *app) prompt(label, start string, ok func(string) tea.Cmd) tea.Cmd {
	in := a.input(start)
	a.line = &prompt{label: label, in: in, ok: ok}
	return a.line.in.Focus()
}

func (a *app) input(start string) textinput.Model {
	in := textinput.New()
	in.Prompt = ""
	in.CharLimit = 4096
	in.TextStyle, in.Cursor.TextStyle, in.Cursor.Style = a.th.bright, a.th.bright, a.th.bright
	in.PlaceholderStyle = a.th.dim
	in.SetValue(start)
	in.CursorEnd()
	return in
}

func (a *app) command(s string) tea.Cmd {
	verb, rest, _ := strings.Cut(strings.TrimSpace(s), " ")
	rest = strings.TrimSpace(rest)
	named := func(p *pane) []entry {
		if rest == "" {
			return p.picked()
		}
		var out []entry
		for _, e := range p.all {
			if e.name == rest {
				return []entry{e} // a whole name, spaces and all
			}
		}
		seen := map[string]bool{}
		add := func(fits func(entry) bool) (hit bool) {
			for _, e := range p.all {
				if fits(e) {
					hit = true
					if !seen[e.name] {
						out = append(out, e)
						seen[e.name] = true
					}
				}
			}
			return hit
		}
		for _, w := range split(rest) {
			hit := add(func(e entry) bool { return e.name == w }) || add(func(e entry) bool {
				ok, _ := path.Match(w, e.name) // like a shell, * leaves dot files alone
				return ok && (e.name[0] != '.' || w[0] == '.')
			})
			if !hit {
				a.say("No %s here, so nothing was copied", w)
				return nil
			}
		}
		return out
	}
	switch verb {
	case "":
	case "put", "get":
		side := onLocal
		if verb == "get" {
			side = onRemote
		}
		es := named(a.side(side))
		if es == nil && rest != "" {
			return nil
		}
		return a.copy(side, es)
	case "lcd":
		return a.cd(onLocal, unescape(rest))
	case "cd":
		return a.cd(onRemote, unescape(rest))
	case "mkdir":
		if a.focus == onRemote && a.conn != nil || a.focus == onLocal {
			return a.mkdir(rest)
		}
		a.say("Move to a file pane first")
	case "connect", "open":
		h, err := a.find(rest)
		if err != nil {
			a.say("%v", err)
			return nil
		}
		return a.connect(h)
	case "setup":
		a.setup = newSetup(a, false)
	case "help":
		a.help = true
	case "quit", "exit", "bye":
		return a.quit()
	default:
		a.say("Unknown command %s. Try put, get, cd, lcd, mkdir, connect, setup, help or quit", verb)
	}
	return nil
}

func (a *app) cd(side int, to string) tea.Cmd {
	p := a.side(side)
	if p.fs == nil {
		a.say("Not connected")
		return nil
	}
	if side == onLocal {
		if to = hosts.Expand(to, a.home); to == "" {
			to = a.home
		}
		if !filepath.IsAbs(to) {
			to = filepath.Join(p.dir, to)
		}
		return a.open(side, filepath.Clean(to), "")
	}
	p.seq++
	seq, f, dir := p.seq, p.fs, p.dir
	return func() tea.Msg {
		if to == "" || to == "~" || strings.HasPrefix(to, "~/") {
			to = remoteHome(to)
		} else if !path.IsAbs(to) {
			to = path.Join(dir, to)
		}
		full, err := f.RealPath(to)
		if err != nil {
			return listedMsg{side: side, seq: seq, err: err}
		}
		es, err := list(f, full)
		return listedMsg{side, seq, full, "", es, err}
	}
}

// ---- events

func (a *app) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	c := a.update(msg)
	if a.waiting != nil && a.ask == nil && a.line == nil && a.form == nil && a.setup == nil && !a.help {
		m := *a.waiting
		a.waiting = nil
		a.conflict(m)
	}
	return a, c
}

func (a *app) update(msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		a.w, a.h = m.Width, m.Height
	case listedMsg:
		p := a.side(m.side)
		if m.seq != p.seq {
			return nil
		}
		if m.err != nil {
			a.say("%v", m.err)
			return nil
		}
		p.show(m.dir, m.es, m.focus)
	case dialedMsg:
		return a.dialed(m)
	case completedMsg:
		a.completed(m)
	case testedMsg:
		if a.setup != nil {
			a.setup.tests[m.name] = m.text
		}
	case lostMsg:
		if m.conn == a.conn {
			a.conn, a.remote = nil, pane{hidden: a.remote.hidden, seq: a.remote.seq + 1}
			if a.focus == onRemote {
				a.focus = onHosts
			}
			a.say("%s disconnected. Press h, then enter, to reconnect.", a.host.Name)
		}
	case conflictMsg:
		a.waiting = &m
	case doneMsg:
		return a.done(m)
	case introMsg:
		return a.introStep()
	case walkMsg:
		return a.stepWalk()
	case quitMsg:
		return tea.Quit
	case tickMsg:
		if a.job == nil {
			return nil
		}
		now, done := time.Now(), a.job.prog.Get().Done
		if dt := now.Sub(a.job.at).Seconds(); dt > 0.15 {
			a.job.rate = 0.7*a.job.rate + 0.3*float64(done-a.job.last)/dt
			a.job.last, a.job.at = done, now
		}
		return tea.Batch(tick(), a.startWalk())
	case didMsg:
		if m.err != nil {
			a.say("%v", m.err)
		} else {
			a.say("%s", m.text)
		}
		return a.open(m.side, a.side(m.side).dir, m.focus)
	case tea.KeyMsg:
		if !a.began.IsZero() {
			return a.introKey(m.String())
		}
		return a.key(m)
	default: // cursor blinking
		if a.line != nil {
			var c tea.Cmd
			a.line.in, c = a.line.in.Update(msg)
			return c
		}
		if a.form != nil {
			return a.form.update(msg)
		}
	}
	return nil
}

func (a *app) key(m tea.KeyMsg) tea.Cmd {
	k := m.String()
	if k == "ctrl+c" {
		if a.job != nil && a.ask != nil {
			a.leaving = true
			a.job.cancel()
			return tea.Tick(5*time.Second, func(time.Time) tea.Msg { return quitMsg{} })
		}
		return a.quit()
	}
	switch {
	case a.ask != nil:
		if time.Since(a.ask.at) < 500*time.Millisecond {
			return nil
		}
		f := a.ask.keys[k]
		if f != nil || k == "esc" || k == "n" && a.ask.keys["y"] != nil {
			a.ask = nil
		}
		if f != nil {
			return f()
		}
		return nil
	case a.line != nil:
		return a.typing(m)
	case a.form != nil:
		return a.formKey(m)
	case a.setup != nil:
		return a.setup.key(a, k)
	case a.help:
		a.help = false
		return nil
	}

	switch k {
	case "q":
		return a.quit()
	case "?":
		a.help = true
		return nil
	case "tab":
		a.focus = (a.focus + 1) % 3
		if a.focus == onRemote && a.conn == nil {
			a.focus = onHosts
		}
		return nil
	case "shift+tab":
		a.focus = (a.focus + 2) % 3
		if a.focus == onRemote && a.conn == nil {
			a.focus = onLocal
		}
		return nil
	case "h":
		a.focus = onHosts
		return nil
	case "o":
		return a.newForm()
	case "s":
		a.setup = newSetup(a, false)
		return nil
	case ":":
		c := a.prompt(">", "", a.command)
		a.line.complete = a.completeCommand
		return c
	case "p":
		return a.copy(onLocal, a.local.picked())
	case "g":
		if a.conn == nil {
			return a.copy(onRemote, nil)
		}
		return a.copy(onRemote, a.remote.picked())
	case "x":
		if a.job != nil {
			a.job.cancel()
		}
		return nil
	}
	if a.focus == onHosts {
		return a.hostKey(k)
	}
	return a.paneKey(k)
}

func (a *app) typing(m tea.KeyMsg) tea.Cmd {
	l := a.line
	l.hint = ""
	switch m.String() {
	case "tab":
		return a.complete()
	case "esc":
		a.line = nil
		if l.change != nil {
			l.change("")
		}
		return nil
	case "enter":
		a.line = nil
		return l.ok(l.in.Value())
	}
	var c tea.Cmd
	l.in, c = l.in.Update(m)
	if l.change != nil {
		l.change(l.in.Value())
	}
	return c
}

func (a *app) hostKey(k string) tea.Cmd {
	switch k {
	case "up", "k":
		a.hostCur = max(0, a.hostCur-1)
	case "down", "j":
		a.hostCur = min(len(a.hosts), a.hostCur+1)
	case "enter":
		if a.hostCur == len(a.hosts) {
			return a.newForm()
		}
		return a.connect(a.hosts[a.hostCur])
	case "d":
		if a.hostCur >= len(a.hosts) {
			return nil
		}
		h := a.hosts[a.hostCur]
		if h.From != "" {
			a.say("%s comes from %s. Press s to hide it in setup.", h.Name, a.short(h.From))
			return nil
		}
		a.ask = &question{
			lines: []string{"Forget " + h.Name + "?", "  " + h.Address(), "Only sneakernet's saved address goes. Nothing on the host changes.", "y forget   n keep"},
			keys: map[string]func() tea.Cmd{"y": func() tea.Cmd {
				var keep []hosts.Host
				for _, s := range a.cfg.Saved {
					if s.Name != h.Name {
						keep = append(keep, s)
					}
				}
				a.cfg.Saved = keep
				a.save()
				a.reloadHosts()
				return nil
			}},
		}
	}
	return nil
}

func (a *app) save() {
	if err := a.cfg.Save(); err != nil {
		a.say("Could not save settings: %v", err)
	}
}

func (a *app) short(p string) string {
	if strings.HasPrefix(p, a.home+string(filepath.Separator)) {
		return "~" + p[len(a.home):]
	}
	return p
}

func (a *app) paneKey(k string) tea.Cmd {
	p := a.side(a.focus)
	if p.fs == nil {
		return nil
	}
	page := max(1, a.rows()-1)
	switch k {
	case "up", "k":
		p.move(-1)
	case "down", "j":
		p.move(1)
	case "pgup", "ctrl+b":
		p.move(-page)
	case "pgdown", "ctrl+f":
		p.move(page)
	case "home":
		p.move(-len(p.view))
	case "end":
		p.move(len(p.view))
	case " ":
		p.mark()
	case "a":
		p.markAll()
	case "enter", "right", "l":
		if p.cur < len(p.view) && p.view[p.cur].dir {
			if p.view[p.cur].name == ".." {
				return a.up(p)
			}
			return a.open(a.focus, p.fs.Join(p.dir, p.view[p.cur].name), "")
		}
	case "backspace", "left":
		return a.up(p)
	case ".":
		p.hidden = !p.hidden
		p.refilter()
	case "R":
		return a.refresh(a.focus)
	case "/":
		c := a.prompt("filter", p.filter, func(string) tea.Cmd { return nil })
		a.line.change = func(s string) { p.filter = s; p.refilter() }
		return c
	case "n":
		return a.prompt("new folder", "", a.mkdir)
	case "r":
		return a.rename()
	case "d":
		a.remove()
	case "esc":
		p.filter, p.marks = "", nil
		p.refilter()
	}
	return nil
}

func (a *app) up(p *pane) tea.Cmd { return a.open(a.focus, p.fs.Dir(p.dir), p.fs.Base(p.dir)) }
