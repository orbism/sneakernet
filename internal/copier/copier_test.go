package copier

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/orbism/sneakernet/internal/fsys"
	"github.com/pkg/sftp"
)

// remote talks to the system's real sftp-server over a pipe, no network involved.
func remote(t *testing.T) (fsys.Remote, *exec.Cmd) {
	t.Helper()
	for _, p := range []string{"/usr/libexec/sftp-server", "/usr/lib/openssh/sftp-server", "/usr/libexec/openssh/sftp-server", "/usr/lib/ssh/sftp-server"} {
		if _, err := os.Stat(p); err != nil {
			continue
		}
		cmd := exec.Command(p)
		in, _ := cmd.StdinPipe()
		out, _ := cmd.StdoutPipe()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		c, err := sftp.NewClientPipe(out, in, sftp.UseConcurrentWrites(true))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close(); cmd.Process.Kill(); cmd.Wait() })
		return fsys.Remote{C: c}, cmd
	}
	t.Skip("no sftp-server here")
	return fsys.Remote{}, nil
}

func write(t *testing.T, p, s string, m fs.FileMode) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), m); err != nil {
		t.Fatal(err)
	}
	os.Chmod(p, m)
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func noLeftovers(t *testing.T, dir string) {
	t.Helper()
	filepath.WalkDir(dir, func(p string, _ fs.DirEntry, _ error) error {
		if strings.HasPrefix(filepath.Base(p), ".snet-") {
			t.Errorf("left behind %s", p)
		}
		return nil
	})
}

func always(a Action) func(Conflict) Action { return func(Conflict) Action { return a } }

func bothWays(t *testing.T, f func(t *testing.T, src, dst fsys.FS)) {
	t.Run("put", func(t *testing.T) { r, _ := remote(t); f(t, fsys.Local{}, r) })
	t.Run("get", func(t *testing.T) { r, _ := remote(t); f(t, r, fsys.Local{}) })
}

func TestTree(t *testing.T) {
	bothWays(t, func(t *testing.T, src, dst fsys.FS) {
		a, b := t.TempDir(), t.TempDir()
		big := make([]byte, 5<<20+123)
		rand.New(rand.NewSource(1)).Read(big)
		write(t, a+"/d/big.bin", string(big), 0o644)
		write(t, a+"/d/sub/empty", "", 0o644)
		write(t, a+"/d/sub/key", "secret", 0o600)
		write(t, a+"/d/run me.sh", "#!", 0o777)
		os.Mkdir(a+"/d/void", 0o755)
		os.Symlink("sub", a+"/d/dirlink")
		os.Symlink("sub/key", a+"/d/filelink")
		syscall.Mkfifo(a+"/d/pipe", 0o600)
		old := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
		os.Chtimes(a+"/d/sub/key", old, old)

		var p Progress
		res := Job{Src: src, Dst: dst, Items: []string{a + "/d"}, Dir: b}.Run(context.Background(), &p)
		if res.Err != nil || res.Files != 5 || len(res.Problems) != 2 || res.Done != res.Total {
			t.Fatalf("%+v", res)
		}
		if !bytes.Equal([]byte(read(t, b+"/d/big.bin")), big) || read(t, b+"/d/filelink") != "secret" || read(t, b+"/d/sub/empty") != "" {
			t.Fatal("contents differ")
		}
		k, _ := os.Stat(b + "/d/sub/key")
		s, _ := os.Stat(b + "/d/run me.sh")
		if k.Mode().Perm() != 0o600 || !k.ModTime().Equal(old) || s.Mode().Perm() != 0o755 {
			t.Fatal(k.Mode(), k.ModTime(), s.Mode())
		}
		if fi, err := os.Stat(b + "/d/void"); err != nil || !fi.IsDir() {
			t.Fatal("empty folder missing")
		}
		noLeftovers(t, b)
	})
}

func TestExisting(t *testing.T) {
	for _, c := range []struct {
		act             Action
		main, sibling   string
		copied, skipped int
	}{{Skip, "old", "", 0, 1}, {KeepBoth, "old", "new", 1, 0}, {Replace, "new", "", 1, 0}, {Stop, "old", "", 0, 0}} {
		bothWays(t, func(t *testing.T, src, dst fsys.FS) {
			a, b := t.TempDir(), t.TempDir()
			write(t, a+"/x.txt", "new", 0o644)
			write(t, b+"/x.txt", "old", 0o640)
			res := Job{Src: src, Dst: dst, Items: []string{a + "/x.txt"}, Dir: b, OnExists: always(c.act)}.Run(context.Background(), &Progress{})
			if len(res.Problems) != 0 || res.Files != c.copied || res.Skipped != c.skipped || (c.act == Stop) != (res.Err != nil) {
				t.Fatalf("%+v", res)
			}
			if got := read(t, b+"/x.txt"); got != c.main {
				t.Fatal(got)
			}
			if fi, _ := os.Stat(b + "/x.txt"); fi.Mode().Perm() != 0o640 {
				t.Fatal("permissions changed", fi.Mode())
			}
			if c.sibling != "" && read(t, b+"/x.1.txt") != c.sibling {
				t.Fatal("keep both")
			}
			noLeftovers(t, b)
		})
	}
}

func TestReplaceKeepsLink(t *testing.T) {
	bothWays(t, func(t *testing.T, src, dst fsys.FS) {
		a, b := t.TempDir(), t.TempDir()
		write(t, a+"/x", "new", 0o644)
		write(t, b+"/real/x", "old", 0o644)
		os.Symlink("real/x", b+"/x")
		Job{Src: src, Dst: dst, Items: []string{a + "/x"}, Dir: b, OnExists: always(Replace)}.Run(context.Background(), &Progress{})
		if l, err := os.Readlink(b + "/x"); err != nil || l != "real/x" || read(t, b+"/real/x") != "new" {
			t.Fatal("link lost", l, err)
		}
	})
}

func TestTypeClash(t *testing.T) {
	bothWays(t, func(t *testing.T, src, dst fsys.FS) {
		a, b := t.TempDir(), t.TempDir()
		write(t, a+"/one/f", "1", 0o644)
		write(t, a+"/two", "2", 0o644)
		write(t, b+"/one", "keep", 0o644)
		write(t, b+"/two/keep", "keep", 0o644)
		res := Job{Src: src, Dst: dst, Items: []string{a + "/one", a + "/two"}, Dir: b, OnExists: always(Replace)}.Run(context.Background(), &Progress{})
		if len(res.Problems) != 2 || read(t, b+"/one") != "keep" || read(t, b+"/two/keep") != "keep" {
			t.Fatalf("%+v", res)
		}
	})
}

// A file copied onto itself, as when the host is this very machine, must survive.
func TestOntoItself(t *testing.T) {
	bothWays(t, func(t *testing.T, src, dst fsys.FS) {
		a := t.TempDir()
		write(t, a+"/x", "precious", 0o644)
		Job{Src: src, Dst: dst, Items: []string{a + "/x"}, Dir: a, OnExists: always(Replace)}.Run(context.Background(), &Progress{})
		if read(t, a+"/x") != "precious" {
			t.Fatal("lost")
		}
	})
}

func TestCancelMidFile(t *testing.T) {
	bothWays(t, func(t *testing.T, src, dst fsys.FS) {
		a, b := t.TempDir(), t.TempDir()
		write(t, a+"/x", strings.Repeat("n", 200<<20), 0o644)
		write(t, b+"/x", "old", 0o644)
		ctx, cancel := context.WithCancel(context.Background())
		p := &Progress{}
		go func() {
			for p.Get().Done == 0 {
				time.Sleep(time.Millisecond)
			}
			cancel()
		}()
		res := Job{Src: src, Dst: dst, Items: []string{a + "/x"}, Dir: b, OnExists: always(Replace)}.Run(ctx, p)
		if !errors.Is(res.Err, context.Canceled) || read(t, b+"/x") != "old" {
			t.Fatalf("%+v", res)
		}
		noLeftovers(t, b)
	})
}

func TestConnectionDies(t *testing.T) {
	for _, put := range []bool{true, false} {
		r, cmd := remote(t)
		a, b := t.TempDir(), t.TempDir()
		write(t, a+"/x", strings.Repeat("n", 200<<20), 0o644)
		write(t, a+"/y", "n", 0o644)
		write(t, b+"/x", "old", 0o644)
		p := &Progress{}
		go func() {
			for p.Get().Done == 0 {
				time.Sleep(time.Millisecond)
			}
			cmd.Process.Kill()
		}()
		j := Job{Src: fsys.Local{}, Dst: r, Items: []string{a + "/x", a + "/y"}, Dir: b, OnExists: always(Replace)}
		if !put {
			j.Src, j.Dst = r, fsys.Local{}
		}
		res := j.Run(context.Background(), p)
		if res.Files != 0 || len(res.Problems) == 0 || read(t, b+"/x") != "old" {
			t.Fatalf("put=%v %+v", put, res)
		}
		if !put {
			noLeftovers(t, b)
		}
		t.Logf("put=%v err=%v problems=%q", put, res.Err, res.Problems)
	}
}

func TestMoveNeverOverwrites(t *testing.T) {
	r, _ := remote(t)
	for _, f := range []fsys.FS{fsys.Local{}, r} {
		d := t.TempDir()
		write(t, d+"/a", "a", 0o644)
		write(t, d+"/b", "b", 0o644)
		if err := f.Move(d+"/a", d+"/b"); !errors.Is(err, fsys.ErrExists) || read(t, d+"/b") != "b" {
			t.Fatal(err)
		}
		if err := f.Move(d+"/a", d+"/c"); err != nil || read(t, d+"/c") != "a" {
			t.Fatal(err)
		}
		// Deleting a folder must not reach through links.
		write(t, d+"/del/f", "f", 0o644)
		os.Symlink(d+"/b", d+"/del/l")
		os.Symlink(d, d+"/del/up")
		if err := f.RemoveAll(d + "/del"); err != nil || read(t, d+"/b") != "b" {
			t.Fatal(err)
		}
	}
}

func TestSafeName(t *testing.T) {
	for _, n := range []string{"", ".", "..", "../x", "/", "a/b", "a\x00"} {
		if SafeName(n) {
			t.Errorf("%q", n)
		}
	}
}
