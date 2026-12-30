package ui

import (
	"path"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/orbism/sneakernet/internal/fsys"
	"github.com/orbism/sneakernet/internal/hosts"
)

var verbs = []string{"cd", "connect", "get", "help", "lcd", "mkdir", "put", "quit", "setup"}

// completer looks at a half-typed line. It returns the part to leave alone, and
// a search for what could replace the rest, which runs in the background.
type completer func(typed string) (keep string, find func() []string)

type completedMsg struct {
	line        *prompt
	typed, keep string
	found       []string
}

func (a *app) complete() tea.Cmd {
	l := a.line
	if l.complete == nil {
		return nil
	}
	typed := l.in.Value()
	keep, find := l.complete(typed)
	if find == nil {
		return nil
	}
	return func() tea.Msg { return completedMsg{l, typed, keep, find()} }
}

func (a *app) completed(m completedMsg) {
	l := a.line
	if l == nil || l != m.line || l.in.Value() != m.typed {
		return // the person typed on
	}
	if len(m.found) == 0 {
		l.hint = "no match"
		return
	}
	text := escape(common(m.found))
	if len(m.found) == 1 {
		if !strings.HasSuffix(text, "/") {
			text += " "
		}
	} else {
		var names []string
		for _, f := range m.found {
			n := path.Base(f)
			if strings.HasSuffix(f, "/") {
				n += "/"
			}
			names = append(names, n)
		}
		l.hint = strings.Join(names, "  ")
	}
	l.in.SetValue(m.keep + text)
	l.in.CursorEnd()
}

func (a *app) completeCommand(typed string) (string, func() []string) {
	verb, rest, spaced := strings.Cut(typed, " ")
	if !spaced {
		return "", func() []string { return matching(verbs, verb) }
	}
	side := onLocal
	if verb == "cd" || verb == "get" {
		side = onRemote
	}
	p := a.side(side)
	switch verb {
	case "cd", "lcd":
		if p.fs == nil {
			return "", nil
		}
		return verb + " ", paths(p.fs, p.dir, a.home, unescape(rest), true)
	case "put", "get":
		at := lastWord(rest)
		word := unescape(rest[at:])
		var names []string
		for _, e := range p.all {
			if !strings.HasPrefix(e.name, ".") || strings.HasPrefix(word, ".") {
				names = append(names, e.name)
			}
		}
		return verb + " " + rest[:at], func() []string { return matching(names, word) }
	case "connect", "open":
		var names []string
		for _, h := range a.hosts {
			names = append(names, h.Name)
		}
		return verb + " ", func() []string { return matching(names, unescape(rest)) }
	}
	return "", nil
}

// completeLocal completes a path on this machine, for the setup questions.
func (a *app) completeLocal(dirsOnly bool) completer {
	return func(typed string) (string, func() []string) {
		return "", paths(fsys.Local{}, a.home, a.home, unescape(typed), dirsOnly)
	}
}

// paths finds what a half-typed path could become. Folders end in a slash.
func paths(f fsys.FS, dir, home, word string, dirsOnly bool) func() []string {
	return func() []string {
		if word == "~" {
			return []string{"~/"}
		}
		at := strings.LastIndex(word, "/") + 1
		parent, start := word[:at], word[at:]
		if start == ".." {
			return []string{word + "/"}
		}
		look := f.Join(dir, parent)
		if _, local := f.(fsys.Local); local {
			if p := hosts.Expand(parent, home); filepath.IsAbs(p) {
				look = p
			}
		} else if strings.HasPrefix(parent, "/") {
			look = parent
		} else if strings.HasPrefix(parent, "~/") {
			look = "./" + remoteHome(parent)
		}
		es, err := list(f, look)
		if err != nil {
			return nil
		}
		var names []string
		for _, e := range es {
			if dirsOnly && !e.dir || strings.HasPrefix(e.name, ".") && !strings.HasPrefix(start, ".") {
				continue
			}
			if e.dir {
				e.name += "/"
			}
			names = append(names, e.name)
		}
		names = matching(names, start)
		for i := range names {
			names[i] = parent + names[i]
		}
		return names
	}
}

// matching prefers the exact letter case, and ignores case if nothing fits.
func matching(all []string, start string) (out []string) {
	for _, s := range all {
		if strings.HasPrefix(s, start) {
			out = append(out, s)
		}
	}
	if out != nil {
		return out
	}
	for _, s := range all {
		if strings.HasPrefix(strings.ToLower(s), strings.ToLower(start)) {
			out = append(out, s)
		}
	}
	return out
}

// common is the longest start shared by all, by whole characters.
func common(all []string) string {
	first := []rune(all[0])
	n := len(first)
	for _, s := range all[1:] {
		r := []rune(s)
		n = min(n, len(r))
		for i := 0; i < n; i++ {
			if r[i] != first[i] {
				n = i
			}
		}
	}
	return string(first[:n])
}

// Typed names follow shell habits: a backslash or quotes protect spaces.

func escape(s string) string {
	return strings.NewReplacer(`\`, `\\`, " ", `\ `, `"`, `\"`, "'", `\'`).Replace(s)
}

func unescape(s string) string {
	var b strings.Builder
	walk(s, func(_ int, r rune, _ bool) { b.WriteRune(r) })
	return b.String()
}

// split cuts at spaces that are not protected.
func split(s string) (out []string) {
	var b strings.Builder
	end := func() {
		if b.Len() > 0 {
			out = append(out, b.String())
			b.Reset()
		}
	}
	walk(s, func(_ int, r rune, plain bool) {
		if plain && r == ' ' {
			end()
			return
		}
		b.WriteRune(r)
	})
	end()
	return out
}

func lastWord(s string) (at int) {
	walk(s, func(i int, r rune, plain bool) {
		if plain && r == ' ' {
			at = i + 1
		}
	})
	return at
}

// walk visits each character without its quoting. plain is false for protected ones.
func walk(s string, f func(i int, r rune, plain bool)) {
	var quote rune
	esc := false
	for i, r := range s {
		switch {
		case esc:
			f(i, r, false)
			esc = false
		case r == '\\' && quote != '\'':
			esc = true
		case quote != 0 && r == quote:
			quote = 0
		case quote == 0 && (r == '\'' || r == '"'):
			quote = r
		default:
			f(i, r, quote == 0)
		}
	}
}
