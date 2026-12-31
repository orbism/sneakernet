package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const railWidth = 17

// cell makes text exactly w columns wide.
func cell(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = ansi.Truncate(clean(s), w, "~")
	return s + strings.Repeat(" ", max(0, w-ansi.StringWidth(s)))
}

// tail keeps the end of a path, which says more than its start.
func tail(s string, w int) string {
	r := []rune(clean(s))
	for ansi.StringWidth(string(r)) > w && len(r) > 1 {
		r = append([]rune{'~'}, r[2:]...)
	}
	return cell(string(r), w)
}

// fit drops whole key hints until the rest fits, keeping the last, which is how to leave.
func fit(s string, w int) string {
	hints := strings.Split(s, "   ")
	for len(hints) > 1 && ansi.StringWidth(strings.Join(hints, "   ")) > w {
		hints = slices.Delete(hints, len(hints)-2, len(hints)-1)
	}
	return strings.Join(hints, "   ")
}

// scroll gives the first row to draw so that cur stays in view.
func scroll(cur, n, rows int) int {
	return max(0, min(cur-rows/2, n-rows))
}

func (a *app) rows() int { return a.h - 13 - a.barRows() }

func (a *app) View() string {
	if a.w == 0 {
		return ""
	}
	if !a.began.IsZero() {
		return intro("SNEAKERNET", a.th.ink(), a.w, a.h, time.Since(a.began), still())
	}
	if a.w < 72 || a.h < 20 {
		return fmt.Sprintf("sneakernet needs a window of 72 by 20 or more.\nThis one is %d by %d.", a.w, a.h)
	}
	t, in := a.th, a.w-4
	link := "NOT CONNECTED"
	switch {
	case a.dialing != "":
		link = "CALLING  " + a.dialing
	case a.conn != nil:
		link = "LINK UP  " + a.host.Name
	}
	rule := t.dim.Render(strings.Repeat("─", in))
	out := append(a.bar("SNEAKERNET "+a.version, link, in), rule)

	var help string
	var body []string
	switch {
	case a.setup != nil:
		body, help = a.setup.view(a)
	case a.form != nil:
		body, help = a.formView()
	case a.help:
		body, help = a.helpView(), "any key goes back"
	default:
		body = a.panes()
		help = "? help   tab side   space mark   enter open   p put   g get   / filter   h hosts   q quit"
		if a.focus == onHosts {
			help = "? help   enter connect   o type address   d forget   s setup   tab side   q quit"
		}
		if a.job != nil {
			help = "? help   x stop copying   tab side   space mark   p put   g get   q quit"
		}
	}
	space := a.rows() + 3
	for len(body) < space {
		body = append(body, "")
	}
	out = append(append(out, body[:space]...), rule)
	out = append(out, a.session()...)
	if a.line != nil {
		if out[len(out)-1] == "" {
			out[len(out)-1] = t.dim.Render(cell(a.line.hint, in))
		}
		help = "enter ok   esc cancel"
		if a.line.complete != nil {
			help = "tab complete   " + help
		}
	}
	switch {
	case a.line != nil:
		label := a.line.label + " "
		a.line.in.Width = in - len(label) - 1
		out = append(out, t.text.Render(label)+a.line.in.View())
	case a.setup == nil && a.form == nil && !a.help && a.ask == nil:
		out = append(out, t.dim.Render("> press : to type a command"))
	default:
		out = append(out, "")
	}
	mark := fmt.Sprintf("© %d %s", time.Now().Year(), brand)
	room := in - lipgloss.Width(mark) - 3
	out = append(out, t.dim.Render(cell(fit(help, room), room)+"   "+mark))

	pad := t.text.Render("  ")
	for i, l := range out {
		l = ansi.Truncate(l, in, "")
		out[i] = pad + l + t.text.Render(strings.Repeat(" ", max(0, a.w-2-ansi.StringWidth(l))))
	}
	for len(out) < a.h {
		out = append(out, t.text.Render(strings.Repeat(" ", a.w)))
	}
	return strings.Join(out[:a.h], "\n")
}

func cellRight(s string, w int) string { return ansi.Truncate(clean(s), max(0, w), "~") }

func (a *app) panes() []string {
	t, rows := a.th, a.rows()
	lw := (a.w - 4 - railWidth - 6) / 2
	rw := a.w - 4 - railWidth - 6 - lw
	head := func(label, dir string, w int, on bool) string {
		st := t.text
		if on {
			st = t.bright
		}
		return st.Render(label + "  " + tail(dir, w-len(label)-2))
	}
	sep := t.dim.Render(" │ ")
	line := func(x, y, z string) string { return x + sep + y + sep + z }
	rail := t.text
	if a.focus == onHosts {
		rail = t.bright
	}
	blank := func(w int) string { return t.text.Render(strings.Repeat(" ", w)) }
	out := []string{
		line(rail.Render(cell("HOSTS", railWidth)), head("LOCAL", a.short(a.local.dir), lw, a.focus == onLocal), head("REMOTE", a.remote.dir, rw, a.focus == onRemote)),
		line(blank(railWidth), blank(lw), blank(rw)),
	}
	hs, l, r := a.hostRows(rows), a.paneRows(&a.local, lw, rows, a.focus == onLocal), a.paneRows(&a.remote, rw, rows, a.focus == onRemote)
	for i := 0; i < rows; i++ {
		out = append(out, line(hs[i], l[i], r[i]))
	}
	remote := ""
	if a.conn != nil {
		remote = a.remote.summary()
	}
	return append(out, line(blank(railWidth), t.dim.Render(cell(a.local.summary(), lw)), t.dim.Render(cell(remote, rw))))
}

func (a *app) hostRows(rows int) []string {
	t := a.th
	var out []string
	from := scroll(a.hostCur, len(a.hosts)+1, rows)
	for i := from; len(out) < rows; i++ {
		st, text := t.text, ""
		switch {
		case i < len(a.hosts):
			text = "  " + a.hosts[i].Name
			if a.conn != nil && a.hosts[i].Name == a.host.Name {
				text, st = "* "+a.hosts[i].Name, t.bright
			}
		case i == len(a.hosts):
			text, st = "+ type address", t.dim
		}
		if i == a.hostCur && a.focus == onHosts {
			st = t.pick
		}
		out = append(out, st.Render(cell(text, railWidth)))
	}
	return out
}

func (a *app) paneRows(p *pane, w, rows int, on bool) []string {
	t := a.th
	var out []string
	if p.fs == nil {
		for _, s := range []string{"Not connected.", "", "Choose a host on the left,", "or press o to type an address."} {
			out = append(out, t.dim.Render(cell("  "+s, w)))
		}
	} else {
		if p.cur < p.top {
			p.top = p.cur
		}
		if p.cur >= p.top+rows {
			p.top = p.cur - rows + 1
		}
		p.top = max(0, min(p.top, len(p.view)-rows))
		for i := p.top; i < min(len(p.view), p.top+rows); i++ {
			e := p.view[i]
			name, sz, date := e.name, size(e.size), when(e.mod)
			if e.dir {
				name, sz = name+"/", ""
			}
			gutter, st := "  ", t.text
			if p.marks[e.name] {
				gutter, st = "> ", t.bright
			}
			if on && i == p.cur {
				if st = t.pick; p.marks[e.name] {
					st = t.pickBright
				}
			}
			right := fmt.Sprintf("%8s", sz)
			if w >= 32 {
				right += fmt.Sprintf("  %6s", date)
			}
			out = append(out, st.Render(cell(gutter+name, w-len(right))+right))
		}
	}
	for len(out) < rows {
		out = append(out, t.text.Render(strings.Repeat(" ", w)))
	}
	return out[:rows]
}

// session is the log, or a question when there is one. Always six lines.
func (a *app) session() []string {
	t, in := a.th, a.w-4
	out := make([]string, 0, 6)
	if a.ask != nil {
		out = append(out, t.bright.Render("QUESTION"))
		for i, l := range a.ask.lines {
			st := t.text
			if i == 0 || i == len(a.ask.lines)-1 {
				st = t.bright
			}
			out = append(out, st.Render(cell(l, in)))
		}
	} else {
		out = append(out, t.bright.Render("SESSION"))
		n := 4
		if a.job != nil {
			n = 3
		}
		for i, l := range a.log[max(0, len(a.log)-n):] {
			st := t.dim
			if i == min(n, len(a.log))-1 && a.job == nil {
				st = t.text
			}
			out = append(out, st.Render(cell(l, in)))
		}
		if a.job != nil {
			out = append(out, a.progress(in))
		}
	}
	for len(out) < 6 {
		out = append(out, "")
	}
	return out[:6]
}

func (a *app) progress(w int) string {
	s := a.job.prog.Get()
	if s.FilesTotal == 0 {
		return a.th.text.Render(cell("Looking through folders", w))
	}
	part := 1.0
	if s.Total > 0 {
		part = min(1, float64(s.Done)/float64(s.Total))
	}
	left := ""
	if a.job.rate > 1 && s.Total > s.Done {
		left = "  " + (time.Duration(float64(s.Total-s.Done)/a.job.rate+1) * time.Second).String() + " left"
	}
	info := fmt.Sprintf(" %3.0f%%  %d of %d  %s/s%s", part*100, min(s.Files+s.Skipped+1, s.FilesTotal), s.FilesTotal, size(int64(a.job.rate)), left)
	if n := len(a.queue); n > 0 {
		info += fmt.Sprintf("  +%d queued", n)
	}
	name := cell(a.job.verb+" "+s.Name, min(34, w/3))
	bar := max(8, w-lipgloss.Width(name)-lipgloss.Width(info)-1)
	full := int(part * float64(bar))
	return a.th.text.Render(cell(name+" "+strings.Repeat("█", full)+strings.Repeat("░", bar-full)+info, w))
}

func (a *app) formView() ([]string, string) {
	t := a.th
	out := []string{t.bright.Render("TYPE AN ADDRESS"), ""}
	for i, in := range a.form.in {
		st := t.dim
		if i == a.form.at {
			st = t.bright
		}
		out = append(out, st.Render(cell(formLabels[i], 12))+in.View())
	}
	return append(out, "", t.bright.Render(cell(a.form.err, a.w-4)), t.dim.Render("ssh asks for a password if it needs one. It is never stored.")),
		"tab next   enter connect   esc cancel"
}

func (a *app) helpView() []string {
	t := a.th
	out := []string{t.bright.Render("KEYS")}
	for _, r := range [][2]string{
		{"tab  h", "switch side, go to hosts"}, {"arrows  enter", "move, open a folder or connect"},
		{"backspace", "up one folder"}, {"space  a", "mark one, mark all"},
		{"p  g", "put to the host, get from it"}, {"x", "stop copying"},
		{"n  r  d", "new folder, rename, delete"}, {"/  .  R", "filter, show hidden files, refresh"},
		{"o  s", "type an address, run setup again"}, {":", "commands: put get cd lcd mkdir connect quit; tab completes"},
	} {
		out = append(out, t.text.Render(cell(r[0], 18))+t.dim.Render(r[1]))
	}
	return out
}
