package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/orbism/sneakernet/internal/config"
	"github.com/orbism/sneakernet/internal/fsys"
	"github.com/orbism/sneakernet/internal/hosts"
)

// ---- typing an address

type form struct {
	in  []textinput.Model
	at  int
	err string
}

var formLabels = []string{"Address", "Port", "Key file", "Start in", "Save as"}

func (a *app) newForm() tea.Cmd {
	f := &form{}
	for _, hint := range []string{"user@host", "22", "leave empty to use ssh's own choice", "home folder", "leave empty to connect once"} {
		in := a.input("")
		in.Placeholder = hint
		in.Width = 50
		f.in = append(f.in, in)
	}
	a.form = f
	return f.in[0].Focus()
}

func (f *form) update(msg tea.Msg) (c tea.Cmd) {
	f.in[f.at], c = f.in[f.at].Update(msg)
	return c
}

func (f *form) move(by int) tea.Cmd {
	f.in[f.at].Blur()
	f.at = (f.at + by + len(f.in)) % len(f.in)
	return f.in[f.at].Focus()
}

func (a *app) formKey(m tea.KeyMsg) tea.Cmd {
	f := a.form
	switch m.String() {
	case "esc":
		a.form = nil
		return nil
	case "tab", "down":
		return f.move(1)
	case "shift+tab", "up":
		return f.move(-1)
	case "enter":
		h, err := hosts.FromAddress(f.in[0].Value(), f.in[1].Value(), f.in[2].Value(), a.home)
		name := strings.TrimSpace(f.in[4].Value())
		if err == nil && name != "" && a.known(name) {
			err = errors.New("there is already a host called " + name)
		}
		if err != nil {
			f.err = err.Error()
			return nil
		}
		h.Start = strings.TrimSpace(f.in[3].Value())
		if name != "" {
			h.Name = name
			a.cfg.Saved = append(a.cfg.Saved, h)
			a.save()
			a.reloadHosts()
		}
		a.form = nil
		return a.connect(h)
	}
	f.err = ""
	return f.update(m)
}

// ---- setup

type source struct {
	path string
	on   bool
	hs   []hosts.Host
	err  error
}

type found struct {
	hosts.Host
	on bool
}

type setup struct {
	first   bool // no config yet
	step    int
	cur     int
	sources []source
	hosts   []found
	tests   map[string]string
	start   string
	exists  string
}

type testedMsg struct{ name, text string }

func newSetup(a *app, first bool) *setup {
	s := &setup{first: first, tests: map[string]string{}, start: a.cfg.LocalStart, exists: a.cfg.OnExists}
	if first {
		s.start = "~"
	}
	chosen := map[string]bool{}
	paths := hosts.Candidates(a.home)
	for _, p := range a.cfg.Sources {
		chosen[p] = true
	}
	for _, p := range append(paths, a.cfg.Sources...) {
		s.add(a, p, first, chosen[p])
	}
	return s
}

func (s *setup) add(a *app, p string, auto, on bool) {
	for i := range s.sources {
		if s.sources[i].path == p {
			s.sources[i].on = s.sources[i].on || on
			s.cur = i
			return
		}
	}
	hs, err := hosts.Load(p, a.home)
	s.sources = append(s.sources, source{p, on || auto && len(hs) > 0, hs, err})
}

func (s *setup) key(a *app, k string) tea.Cmd {
	n := len(s.sources)
	if s.step == 1 {
		n = len(s.hosts)
	}
	switch k {
	case "up", "k":
		s.cur = max(0, s.cur-1)
	case "down", "j":
		s.cur = max(0, min(n-1, s.cur+1))
	case " ":
		if s.cur < n && s.step == 0 {
			s.sources[s.cur].on = !s.sources[s.cur].on
		} else if s.cur < n {
			s.hosts[s.cur].on = !s.hosts[s.cur].on
		}
	case "esc":
		switch {
		case s.step == 1:
			s.step, s.cur = 0, 0
		case s.first:
			return tea.Quit
		default:
			a.setup = nil
		}
	case "q":
		if s.first {
			return tea.Quit
		}
	}
	if s.step == 0 {
		switch k {
		case "a":
			c := a.prompt("file to read", "~/", func(p string) tea.Cmd {
				p = hosts.Expand(unescape(strings.TrimSpace(p)), a.home)
				if !filepath.IsAbs(p) {
					p = filepath.Join(a.home, p)
				}
				if fi, err := os.Stat(p); err != nil || !fi.Mode().IsRegular() {
					a.say("No file at %s", p)
					return nil
				}
				s.cur = len(s.sources)
				s.add(a, filepath.Clean(p), false, true)
				return nil
			})
			a.line.complete = a.completeLocal(false)
			return c
		case "enter":
			s.collect(a)
		}
		return nil
	}
	switch k {
	case "l":
		c := a.prompt("start in, on this machine", escape(s.start), func(p string) tea.Cmd {
			p = unescape(strings.TrimSpace(p))
			if fi, err := os.Stat(hosts.Expand(p, a.home)); p != "" && (err != nil || !fi.IsDir()) {
				a.say("No folder at %s", p)
				return nil
			}
			s.start = p
			return nil
		})
		a.line.complete = a.completeLocal(true)
		return c
	case "e":
		s.exists = map[string]string{config.Ask: config.Skip, config.Skip: config.KeepBoth, config.KeepBoth: config.Ask}[s.exists]
	case "t":
		var cmds []tea.Cmd
		for _, h := range s.hosts {
			if !h.on {
				continue
			}
			h := h.Host
			s.tests[h.Name] = "testing"
			cmds = append(cmds, func() tea.Msg { return testedMsg{h.Name, test(h)} })
		}
		return tea.Batch(cmds...)
	case "enter":
		return s.finish(a)
	}
	return nil
}

func test(h hosts.Host) string {
	c, err := fsys.Dial(h, nil)
	if err != nil {
		return err.Error()
	}
	c.Close()
	return "ok, no password needed"
}

// chosen lists the picked files.
func (s *setup) chosen() (out []string) {
	for _, x := range s.sources {
		if x.on {
			out = append(out, x.path)
		}
	}
	return
}

func (s *setup) collect(a *app) {
	hidden := map[string]bool{}
	for _, n := range a.cfg.Hidden {
		hidden[n] = true
	}
	hs, _ := hosts.LoadAll(s.chosen(), a.home)
	s.hosts, s.step, s.cur = nil, 1, 0
	for _, h := range hs {
		s.hosts = append(s.hosts, found{h, !hidden[h.Name] && !(s.first && h.GitOnly())})
	}
}

func (s *setup) finish(a *app) tea.Cmd {
	c := a.cfg
	c.Sources, c.LocalStart, c.OnExists, c.Hidden = s.chosen(), s.start, s.exists, nil
	listed := map[string]bool{}
	for _, h := range s.hosts {
		listed[h.Name] = true
		if !h.on {
			c.Hidden = append(c.Hidden, h.Name)
		}
	}
	for _, n := range a.cfg.Hidden { // remember choices about files that are off for now
		if !listed[n] {
			c.Hidden = append(c.Hidden, n)
		}
	}
	if err := c.Save(); err != nil {
		a.say("Could not save settings: %v", err)
		return nil
	}
	first := s.first
	a.cfg, a.setup = c, nil
	a.reloadHosts()
	p, _ := config.Path()
	a.say("Settings saved to %s", a.short(p))
	if !first {
		return nil
	}
	if a.focus = onHosts; a.host.Dest != "" {
		return a.connect(a.host) // the host given on the command line
	}
	if s.start == "" {
		return nil
	}
	return a.open(onLocal, hosts.Expand(s.start, a.home), "")
}

func (s *setup) view(a *app) (body []string, help string) {
	t := a.th
	row := func(i int, on bool, text string) string {
		box := "[ ] "
		if on {
			box = "[x] "
		}
		st := t.dim
		if on {
			st = t.text
		}
		if i == s.cur {
			st = t.pick
		}
		return st.Render(cell(box+text, a.w-4))
	}
	room := max(3, a.rows())
	if s.step == 0 {
		body = append(body, t.bright.Render("SETUP 1 OF 2   Where are your hosts?"), "",
			t.text.Render("Pick the files to read. They are never changed, and keys are never copied."), "")
		from := scroll(s.cur, len(s.sources), room/2+1)
		for i := from; i < min(len(s.sources), from+room/2+1); i++ {
			x := s.sources[i]
			n := count(len(x.hs), "host")
			if x.err != nil {
				n = x.err.Error()
			}
			body = append(body, row(i, x.on, cell(a.short(x.path), 34)+n))
		}
		if len(s.sources) == 0 {
			body = append(body, t.dim.Render("No shell or ssh files found. Add one with a, or go on and type addresses."))
		}
		body = append(body, "")
		if s.cur < len(s.sources) {
			hs := s.sources[s.cur].hs
			for i, h := range hs {
				if i == room-room/2-1 && len(hs) > i+1 {
					body = append(body, t.dim.Render(fmt.Sprintf("  and %d more", len(hs)-i)))
					break
				}
				body = append(body, t.dim.Render(cell("  "+cell(h.Name, 18)+h.Address(), a.w-4)))
			}
		}
		return body, "space pick   a add a file   enter next   esc " + map[bool]string{true: "quit", false: "cancel"}[s.first]
	}
	start := s.start
	if start == "" {
		start = "the folder you run snet from"
	}
	body = append(body, t.bright.Render("SETUP 2 OF 2   Which hosts do you want?"), "")
	from := scroll(s.cur, len(s.hosts), room)
	for i := from; i < min(len(s.hosts), from+room); i++ {
		h := s.hosts[i]
		body = append(body, row(i, h.on, cell(h.Name, 18)+cell(h.Address(), 32)+s.tests[h.Name]))
	}
	if len(s.hosts) == 0 {
		body = append(body, t.dim.Render("None found. You can still type addresses."))
	}
	body = append(body, "",
		t.dim.Render(cell("Start in, on this machine", 28))+t.text.Render(clean(start)),
		t.dim.Render(cell("If a file already exists", 28))+t.text.Render(s.exists))
	return body, "space pick   t test logins   l start folder   e if exists   enter save   esc back"
}
