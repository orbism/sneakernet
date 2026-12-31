package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"github.com/orbism/sneakernet/internal/config"
	"github.com/orbism/sneakernet/internal/fsys"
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

func TestFit(t *testing.T) {
	if s := fit("p put   g get   ? help", 15); s != "p put   ? help" {
		t.Fatalf("%q", s)
	}
}

func TestTabCompletion(t *testing.T) {
	r := newRig(t)
	r.a.cfg.Sources = []string{r.home + "/.zshrc"}
	r.a.reloadHosts()
	r.write(r.home+"/work/my file's.txt", "spaced")
	r.write(r.home+"/work/my plan.txt", "plan")
	r.write(r.home+"/work/Sub Dir/deep/x", "x")
	r.write(r.far+"/site/pages/x", "x")
	r.write(r.far+"/site/pictures/x", "x")
	line := func(typed, want string) {
		t.Helper()
		r.keys("esc", ":", typed, "tab")
		r.until("> " + want)
		if got := r.a.line.in.Value(); got != want {
			t.Fatalf("%q became %q, want %q", typed, got, want)
		}
	}
	line("con", "connect ")
	line("connect the", "connect thebox ")
	r.keys("enter")
	r.until("LINK UP  thebox")
	r.until("site/")
	r.run(r.a.refresh(onLocal))
	r.until("my plan.txt")

	line("cd si", "cd site/")
	line("cd site/p", "cd site/p") // two choices
	r.until("pages/  pictures/")
	line("cd site/pag", "cd site/pages/")
	line("cd ~/si", "cd ~/site/")
	line("cd ..", "cd ../")
	r.keys("esc", ":", "cd a", "tab") // a.txt is not a folder
	r.until("no match")
	line("lcd sub", `lcd Sub\ Dir/`)
	line(`lcd Sub\ Dir/d`, `lcd Sub\ Dir/deep/`)
	line("lcd ~/wo", "lcd ~/work/")
	line("put b.txt my", `put b.txt my\ `)
	line(`put b.txt my\ f`, `put b.txt my\ file\'s.txt `)
	r.keys("enter")
	r.until("Sent 2 files")
	if r.read(r.far+"/my file's.txt") != "spaced" || r.read(r.far+"/my plan.txt") != "" {
		t.Fatal("wrong files sent")
	}
	r.keys(":", "put *", "enter")
	r.until("already on thebox")
	r.ready()
	r.keys("S")
	r.until("skipped")
	if r.read(r.far+"/.secret") != "" {
		t.Fatal("* took a hidden file")
	}
	r.keys(":", "put b.txt nosuch", "enter")
	r.until("nothing was copied")
}

func TestSplit(t *testing.T) {
	got := fmt.Sprintf("%q", split(`a\ b "c d"  'e "f' g`))
	if got != `["a b" "c d" "e \"f" "g"]` {
		t.Fatal(got)
	}
	for _, s := range []string{`it's`, `a b`, `q"\z`} {
		if unescape(escape(s)) != s {
			t.Fatal(s)
		}
	}
}

func TestSneakersWalk(t *testing.T) {
	r := newRig(t)
	was := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(was) })
	for _, size := range [][2]int{{72, 20}, {80, 24}, {72, 28}, {100, 30}, {220, 60}} {
		r.do(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		still := r.a.View()
		if !strings.Contains(still, "SNEAKERNET") && !strings.Contains(r.screen(), "SNEAKERNET") {
			t.Fatal("no title")
		}
		r.a.job = &running{began: time.Now()}
		if r.a.startWalk() != nil {
			t.Fatal("walked for a quick copy")
		}
		r.a.job.began = time.Now().Add(-time.Minute)
		if r.a.startWalk() == nil || r.a.startWalk() != nil {
			t.Fatal("should set off exactly once")
		}
		steps := 0
		for ; r.a.walk.on; steps++ {
			if steps == 20 {
				r.a.job = nil // copy finishes: they still walk home
			}
			for i, l := range strings.Split(r.a.View(), "\n") {
				if n := ansi.StringWidth(l); n != size[0] {
					t.Fatalf("%v step %d line %d is %d wide", size, steps, i, n)
				}
			}
			r.a.stepWalk()
			if steps > 1000 {
				t.Fatal("never came home")
			}
		}
		if steps < 30 || r.a.View() != still {
			t.Fatal("did not end where they began", size, steps)
		}
	}
}

func TestFooter(t *testing.T) {
	r := newRig(t)
	for _, w := range []int{72, 100, 200} {
		r.do(tea.WindowSizeMsg{Width: w, Height: 24})
		lines := strings.Split(r.screen(), "\n")
		last := strings.TrimRight(lines[len(lines)-1], " ")
		if !strings.HasSuffix(last, fmt.Sprintf("© %d orbtech.io", time.Now().Year())) || !strings.Contains(last, "? help") || !strings.Contains(last, "q quit") || ansi.StringWidth(last) != w-2 {
			t.Errorf("%d wide: %q", w, last)
		}
	}
}

func TestIntro(t *testing.T) {
	r := newRig(t)
	shows := func(ago time.Duration) bool {
		r.a.began = time.Now().Add(-ago)
		return strings.Contains(r.screen(), byline)
	}
	if !shows(4 * time.Second) {
		t.Fatalf("no intro:\n%s", r.screen())
	}
	for _, s := range [][2]int{{100, 30}, {72, 20}, {30, 6}, {5, 2}, {1, 1}} {
		r.a.w, r.a.h = s[0], s[1]
		if n := strings.Count(r.a.View(), "\n") + 1; n != s[1] {
			t.Errorf("%v: %d lines", s, n)
		}
	}
	r.a.w, r.a.h = 100, 30
	r.a.began = time.Now()
	if r.keys("enter", "d"); r.a.began.IsZero() || r.a.ask != nil {
		t.Error("a key got through early")
	}
	shows(introSkip)
	if r.keys("enter"); !r.a.began.IsZero() {
		t.Error("enter did not skip it")
	}
	shows(introEnd)
	if r.do(introMsg{}); !r.a.began.IsZero() {
		t.Error("it did not end by itself")
	}
	r.a.began = time.Now()
	r.a.dialed(dialedMsg{seq: r.a.dialSeq, err: fsys.ErrNeedsYou})
	if !r.a.began.IsZero() {
		t.Error("ssh has to wait for the intro")
	}
}
