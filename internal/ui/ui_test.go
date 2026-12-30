package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/orbism/sneakernet/internal/config"
)

// rig runs the app without a terminal, against the system's sftp-server behind a stand-in ssh.
type rig struct {
	t    *testing.T
	a    *app
	msgs chan tea.Msg
	home string
	far  string
}

func newRig(t *testing.T) *rig {
	server := ""
	for _, p := range []string{"/usr/libexec/sftp-server", "/usr/lib/openssh/sftp-server", "/usr/libexec/openssh/sftp-server", "/usr/lib/ssh/sftp-server"} {
		if _, err := os.Stat(p); err == nil {
			server = p
		}
	}
	if server == "" {
		t.Skip("no sftp-server here")
	}
	r := &rig{t: t, msgs: make(chan tea.Msg, 100), home: t.TempDir(), far: t.TempDir()}
	bin := t.TempDir()
	r.write(bin+"/ssh", fmt.Sprintf("#!/bin/sh\ncase \"$*\" in *nowhere*) echo 'ssh: connect to host nowhere port 22: Operation timed out' >&2; exit 255;; esac\ncd %q && exec %s\n", r.far, server))
	os.Chmod(bin+"/ssh", 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("XDG_CONFIG_HOME", r.home+"/.config")
	r.write(r.home+"/.zshrc", "alias thebox=\"ssh -i ~/.ssh/id_box deploy@192.0.2.10\"\nalias gone='ssh me@nowhere'\n")
	r.write(r.home+"/.ssh/config", "Host github.com\n User git\n")
	r.write(r.home+"/work/a.txt", "new a")
	r.write(r.home+"/work/b.txt", "new b")
	r.write(r.home+"/work/.secret", "s")
	r.write(r.far+"/a.txt", "old a")
	r.write(r.far+"/site/page.html", "<p>")
	cfg, _, _ := config.Load()
	r.a = newApp("test", r.home, cfg)
	r.a.local.dir = r.home + "/work"
	r.a.send = func(m tea.Msg) { r.msgs <- m }
	r.do(tea.WindowSizeMsg{Width: 100, Height: 30})
	r.run(r.a.Init())
	t.Cleanup(func() {
		if r.a.conn != nil {
			r.a.conn.Close()
		}
	})
	return r
}

func (r *rig) write(p, s string) {
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) read(p string) string { b, _ := os.ReadFile(p); return string(b) }

func (r *rig) run(c tea.Cmd) {
	if c == nil {
		return
	}
	go func() {
		switch m := c().(type) {
		case tea.BatchMsg:
			for _, c := range m {
				r.run(c)
			}
		case nil:
		default:
			r.msgs <- m
		}
	}()
}

func (r *rig) do(m tea.Msg) { _, c := r.a.Update(m); r.run(c) }

func (r *rig) screen() string { return ansi.Strip(r.a.View()) }

// until handles events until the screen shows want.
func (r *rig) until(want string) {
	r.t.Helper()
	end := time.After(5 * time.Second)
	for !strings.Contains(r.screen(), want) {
		select {
		case m := <-r.msgs:
			r.do(m)
		case <-end:
			r.t.Fatalf("never saw %q in:\n%s", want, r.screen())
		}
	}
	for i, l := range strings.Split(r.a.View(), "\n") {
		if n := ansi.StringWidth(l); n != r.a.w {
			r.t.Fatalf("line %d is %d wide:\n%s", i, n, r.screen())
		}
	}
}

func (r *rig) keys(ks ...string) {
	named := map[string]tea.KeyType{"enter": tea.KeyEnter, "esc": tea.KeyEsc, "tab": tea.KeyTab, "down": tea.KeyDown, "space": tea.KeySpace, "backspace": tea.KeyBackspace}
	for _, k := range ks {
		if ty, ok := named[k]; ok {
			m := tea.KeyMsg{Type: ty}
			if k == "space" {
				m.Runes = []rune(" ")
			}
			r.do(m)
			continue
		}
		for _, c := range k {
			r.do(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{c}})
		}
	}
}

// ready skips the pause that protects against stray keys.
func (r *rig) ready() { r.a.ask.at = time.Time{} }

func TestFirstRunToCopy(t *testing.T) {
	r := newRig(t)
	r.a.setup = newSetup(r.a, true)
	r.until("[x] ~/.zshrc")
	r.until("2 hosts")
	t.Log("\n" + r.screen())
	r.keys("enter")
	r.until("[x] thebox")
	r.until("[ ] github.com") // git only, so off to begin with
	r.keys("t")
	r.until("ok, no password needed")
	r.until("Operation timed out")
	t.Log("\n" + r.screen())
	r.keys("l")
	r.a.line.in.SetValue(r.home + "/work")
	r.keys("enter", "enter")
	r.until("a.txt")
	if r.read(r.home+"/.config/sneakernet/config.json") == "" || !strings.Contains(r.read(r.home+"/.zshrc"), "thebox") {
		t.Fatal("config not saved")
	}

	r.keys("enter")
	r.until("LINK UP  thebox")
	r.until("site/")
	if strings.Contains(r.screen(), ".secret") {
		t.Fatal("hidden file shown")
	}
	r.keys("a")
	r.until("2 marked")
	t.Log("\n" + r.screen())
	r.keys("p")
	r.until("a.txt is already on thebox")
	t.Log("\n" + r.screen())
	r.keys("r") // too soon: must be ignored
	if r.a.ask == nil || r.read(r.far+"/a.txt") != "old a" {
		t.Fatal("stray key answered the question")
	}
	r.ready()
	r.keys("k")
	r.until("Sent 2 files")
	r.until("a.1.txt")
	if r.read(r.far+"/a.txt") != "old a" || r.read(r.far+"/a.1.txt") != "new a" || r.read(r.far+"/b.txt") != "new b" {
		t.Fatal("wrong contents")
	}

	r.keys("tab", ":", "get site", "enter")
	r.until("Got 1 file")
	if r.read(r.home+"/work/site/page.html") != "<p>" {
		t.Fatal("folder not fetched")
	}
	r.keys("q")
}

func TestQuestionWaitsForTyping(t *testing.T) {
	r := newRig(t)
	r.a.cfg.Sources = []string{r.home + "/.zshrc"}
	r.a.reloadHosts()
	r.keys("h", "enter")
	r.until("LINK UP")
	r.until("site/")
	r.keys("down", "p", "/")
	time.Sleep(200 * time.Millisecond)
	for len(r.msgs) > 0 {
		r.do(<-r.msgs)
	}
	if r.a.ask != nil {
		t.Fatal("question took the keyboard from the filter")
	}
	r.keys("r", "esc")
	r.until("already on thebox")
	r.ready()
	r.keys("r")
	r.until("Sent 1 file")
	if r.read(r.far+"/a.txt") != "new a" {
		t.Fatal("not replaced")
	}
}

func TestDeleteRenameMkdir(t *testing.T) {
	r := newRig(t)
	r.until("a.txt")
	r.keys("down", "d")
	r.until("Delete a.txt from this machine?")
	r.keys("enter", "n")
	if r.a.ask != nil || r.read(r.home+"/work/a.txt") == "" {
		t.Fatal("deleted without a yes")
	}
	r.keys("r")
	r.a.line.in.SetValue("b.txt")
	r.keys("enter")
	r.until("already exists")
	if r.read(r.home+"/work/b.txt") != "new b" {
		t.Fatal("rename overwrote a file")
	}
	r.keys("n", "fresh", "enter")
	r.until("fresh/")
	// A marked file that the filter hides must not be deleted along with the rest.
	r.keys("a", "/", "b", "enter", "d")
	r.until("Delete b.txt from this machine?")
	r.keys("y")
	r.until("Deleted b.txt")
	if r.read(r.home+"/work/a.txt") == "" {
		t.Fatal("deleted something out of sight")
	}
	if _, err := os.Stat(r.home + "/work/b.txt"); err == nil {
		t.Fatal("not deleted")
	}
}

func TestDropAndFailure(t *testing.T) {
	r := newRig(t)
	r.a.cfg.Sources = []string{r.home + "/.zshrc"}
	r.a.reloadHosts()
	r.keys("h", "enter")
	r.until("LINK UP")
	r.a.conn.Close()
	r.until("thebox disconnected")
	r.until("NOT CONNECTED")
	r.keys("h", "down", "enter")
	r.until("Operation timed out")
	r.keys("p")
	r.until("Not connected.")
	for _, s := range [][2]int{{72, 20}, {80, 24}, {200, 60}, {40, 10}} {
		r.do(tea.WindowSizeMsg{Width: s[0], Height: s[1]})
		if n := strings.Count(r.a.View(), "\n") + 1; s[0] >= 72 && n != s[1] {
			t.Errorf("%v drew %d lines", s, n)
		}
	}
}

func TestSaveAddress(t *testing.T) {
	r := newRig(t)
	r.keys("o", "sam@files.example.com", "tab", "2200", "tab", "tab", "site", "tab", "files")
	r.until("TYPE AN ADDRESS")
	t.Log("\n" + r.screen())
	r.keys("enter")
	r.until("LINK UP  files")
	r.until("page.html")
	c, _, err := config.Load()
	if err != nil || len(c.Saved) != 1 || c.Saved[0].Address() != "sam@files.example.com:2200" {
		t.Fatal(c, err)
	}
	r.write(r.home+"/.config/sneakernet/config.json", "{broken")
	if _, _, err := config.Load(); err == nil {
		t.Fatal("damaged config accepted")
	}
}

func TestClean(t *testing.T) {
	if s := cell("a\x1b[2J\u202eb", 10); strings.ContainsAny(s, "\x1b\u202e") || ansi.StringWidth(s) != 10 {
		t.Fatalf("%q", s)
	}
}
