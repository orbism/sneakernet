package ui

import (
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/orbism/sneakernet/internal/fsys"
)

type entry struct {
	name string
	dir  bool
	size int64
	mod  time.Time
}

// pane is one side of the screen: a folder and what is picked in it.
type pane struct {
	fs     fsys.FS // nil when not connected
	dir    string
	all    []entry
	view   []entry // after hidden files and the filter are left out
	cur    int
	top    int
	marks  map[string]bool
	filter string
	hidden bool // show dot files
	seq    int  // newest listing asked for; older answers are dropped
	note   string
}

func list(f fsys.FS, dir string) ([]entry, error) {
	fis, err := f.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]entry, 0, len(fis))
	for _, fi := range fis {
		e := entry{fi.Name(), fi.IsDir(), fi.Size(), fi.ModTime()}
		if fi.Mode()&fs.ModeSymlink != 0 {
			if t, err := f.Stat(f.Join(dir, fi.Name())); err == nil {
				e.dir, e.size = t.IsDir(), t.Size()
			}
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].dir != out[j].dir {
			return out[i].dir
		}
		a, b := strings.ToLower(out[i].name), strings.ToLower(out[j].name)
		if a != b {
			return a < b
		}
		return out[i].name < out[j].name
	})
	return out, nil
}

// show swaps in a listing. Marks survive a refresh but not a change of folder.
func (p *pane) show(dir string, es []entry, focus string) {
	if dir != p.dir {
		p.marks, p.filter, p.cur, p.top = nil, "", 0, 0
	} else if focus == "" && p.cur < len(p.view) {
		focus = p.view[p.cur].name
	}
	p.dir, p.all, p.note = dir, es, ""
	p.refilter()
	for i, e := range p.view {
		if e.name == focus {
			p.cur = i
		}
	}
}

func (p *pane) refilter() {
	p.view = p.view[:0:0]
	if p.fs != nil && p.fs.Dir(p.dir) != p.dir {
		p.view = append(p.view, entry{name: "..", dir: true})
	}
	for _, e := range p.all {
		if !p.hidden && strings.HasPrefix(e.name, ".") {
			continue
		}
		if strings.Contains(strings.ToLower(e.name), strings.ToLower(p.filter)) {
			p.view = append(p.view, e)
		}
	}
	p.move(0)
}

func (p *pane) move(by int) { p.cur = max(0, min(p.cur+by, len(p.view)-1)) }

func (p *pane) current() (entry, bool) {
	if p.cur < len(p.view) && p.view[p.cur].name != ".." {
		return p.view[p.cur], true
	}
	return entry{}, false
}

func (p *pane) mark() {
	if e, ok := p.current(); ok {
		if p.marks == nil {
			p.marks = map[string]bool{}
		}
		p.marks[e.name] = !p.marks[e.name]
	}
	p.move(1)
}

func (p *pane) markAll() {
	on := len(p.marked()) == 0
	p.marks = map[string]bool{}
	for _, e := range p.view {
		if on && e.name != ".." {
			p.marks[e.name] = true
		}
	}
}

// marked counts only what is on screen, so nothing hidden is ever copied or deleted.
func (p *pane) marked() (out []entry) {
	for _, e := range p.view {
		if p.marks[e.name] {
			out = append(out, e)
		}
	}
	return
}

// picked is the marked files, or the one under the cursor.
func (p *pane) picked() []entry {
	if m := p.marked(); len(m) > 0 {
		return m
	}
	if e, ok := p.current(); ok {
		return []entry{e}
	}
	return nil
}

func (p *pane) summary() string {
	if p.note != "" {
		return p.note
	}
	if m := p.marked(); len(m) > 0 {
		var n int64
		for _, e := range m {
			if !e.dir {
				n += e.size
			}
		}
		return fmt.Sprintf("%d marked, %s", len(m), size(n))
	}
	s := count(len(p.all), "item")
	if p.filter != "" {
		s += ", filter: " + p.filter
	}
	return s
}

func count(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return fmt.Sprintf("%d %s", n, what)
}

func size(n int64) string {
	if n < 1000 {
		return fmt.Sprint(n)
	}
	f := float64(n)
	for _, u := range "KMGTP" {
		if f /= 1024; f < 999.95 {
			return fmt.Sprintf("%.1f%c", f, u)
		}
	}
	return "huge"
}

func when(t time.Time) string {
	switch {
	case t.IsZero():
		return ""
	case t.Year() == time.Now().Year():
		return t.Format("Jan 02")
	}
	return t.Format("  2006")
}

// clean stops file names and server messages from sending control codes to the terminal.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return '?'
		}
		return r
	}, s)
}
