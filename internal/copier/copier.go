// Package copier copies files between two file systems without ever leaving a half-written file in place.
// Each file goes to a temporary name first and is moved into place only once it is complete.
package copier

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"sync"

	"github.com/orbism/sneakernet/internal/fsys"
	"github.com/pkg/sftp"
)

type Action int

const (
	Skip Action = iota
	KeepBoth
	Replace
	Stop
)

type Conflict struct {
	Name     string
	Src, Dst fs.FileInfo
	Left     int // files still to come after this one
}

type Job struct {
	Src, Dst fsys.FS
	Items    []string // full paths on Src
	Dir      string   // folder on Dst
	// OnExists decides what to do when a file is already there. Nil means skip.
	OnExists func(Conflict) Action
}

type Snapshot struct {
	Name                       string
	FileDone, FileSize         int64
	Done, Total                int64
	Files, FilesTotal, Skipped int
}

type Progress struct {
	mu sync.Mutex
	s  Snapshot
}

func (p *Progress) Get() Snapshot { p.mu.Lock(); defer p.mu.Unlock(); return p.s }
func (p *Progress) set(f func(*Snapshot)) {
	p.mu.Lock()
	f(&p.s)
	p.mu.Unlock()
}

type Result struct {
	Snapshot
	Problems []string // files that were not copied, and why
	Err      error    // set when the whole job stopped early
}

type item struct {
	src, rel string // rel uses /
	info     fs.FileInfo
}

func (j Job) Run(ctx context.Context, p *Progress) (res Result) {
	var items []item
	note := func(rel string, err error) {
		res.Problems = append(res.Problems, fmt.Sprintf("%s: %v", rel, err))
	}
	var scan func(src, rel string, top bool)
	scan = func(src, rel string, top bool) {
		if ctx.Err() != nil {
			return
		}
		info, err := j.Src.Lstat(src)
		linked := err == nil && info.Mode()&fs.ModeSymlink != 0
		if linked {
			info, err = j.Src.Stat(src)
		}
		switch {
		case err != nil:
			note(rel, err)
		case info.IsDir() && linked && !top:
			note(rel, errors.New("link to a folder, not followed"))
		case info.IsDir():
			items = append(items, item{src, rel, info})
			es, err := j.Src.ReadDir(src)
			if err != nil {
				note(rel, err)
				return
			}
			for _, e := range es {
				if !SafeName(e.Name()) {
					note(rel, fmt.Errorf("unsafe file name %q", e.Name()))
					continue
				}
				scan(j.Src.Join(src, e.Name()), rel+"/"+e.Name(), false)
			}
		case !info.Mode().IsRegular():
			note(rel, errors.New("not a regular file"))
		default:
			items = append(items, item{src, rel, info})
			p.set(func(s *Snapshot) { s.FilesTotal++; s.Total += info.Size() })
		}
	}
	for _, src := range j.Items {
		name := j.Src.Base(src)
		if !SafeName(name) {
			note(name, errors.New("unsafe file name"))
			continue
		}
		scan(src, name, true)
	}

	var blocked string // a folder that could not be made; skip what is inside
	for _, it := range items {
		if res.Err = ctx.Err(); res.Err != nil {
			break
		}
		if blocked != "" && strings.HasPrefix(it.rel, blocked) {
			continue
		}
		dst := j.Dir
		for _, part := range strings.Split(it.rel, "/") {
			dst = j.Dst.Join(dst, part)
		}
		if it.info.IsDir() {
			if err := j.folder(dst); err != nil {
				note(it.rel, err)
				blocked = it.rel + "/"
			}
			continue
		}
		p.set(func(s *Snapshot) { s.Name, s.FileDone, s.FileSize = it.rel, 0, it.info.Size() })
		copied, err := j.file(ctx, it, dst, p)
		switch {
		case errors.Is(err, context.Canceled):
			res.Err = err
		case err != nil:
			note(it.rel, err)
			p.set(func(s *Snapshot) { s.Total -= it.info.Size(); s.Done -= s.FileDone })
			if lost(err) {
				res.Err = errors.New("connection lost")
			}
		case copied:
			p.set(func(s *Snapshot) { s.Files++ })
		default:
			p.set(func(s *Snapshot) { s.Skipped++; s.Total -= it.info.Size() })
		}
		if res.Err != nil {
			break
		}
	}
	res.Snapshot = p.Get()
	return res
}

func lost(err error) bool {
	return errors.Is(err, sftp.ErrSSHFxConnectionLost) || errors.Is(err, io.ErrClosedPipe) || errors.Is(err, fs.ErrClosed)
}

// SafeName refuses names that could land outside the chosen folder.
func SafeName(n string) bool {
	return n != "" && n != "." && n != ".." && !strings.ContainsAny(n, "/\x00")
}

func (j Job) folder(dst string) error {
	fi, err := j.Dst.Stat(dst)
	if err == nil {
		if !fi.IsDir() {
			return errors.New("a file with this name is in the way")
		}
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return j.Dst.Mkdir(dst)
}

func (j Job) file(ctx context.Context, it item, dst string, p *Progress) (copied bool, err error) {
	mode := it.info.Mode().Perm() &^ 0o022
	replace := false
	old, err := j.Dst.Lstat(dst)
	switch {
	case err == nil:
		if old.Mode()&fs.ModeSymlink != 0 { // work on what the link points at, keep the link
			if dst, err = j.Dst.RealPath(dst); err != nil {
				return false, fmt.Errorf("broken link in the way: %w", err)
			}
			if old, err = j.Dst.Lstat(dst); err != nil {
				return false, fmt.Errorf("broken link in the way: %w", err)
			}
		}
		if !old.Mode().IsRegular() {
			return false, errors.New("a folder or special file with this name is in the way")
		}
		act := Skip
		if j.OnExists != nil {
			s := p.Get()
			act = j.OnExists(Conflict{it.rel, it.info, old, s.FilesTotal - s.Files - s.Skipped - 1})
		}
		switch act {
		case Skip:
			return false, nil
		case Stop:
			return false, context.Canceled
		case KeepBoth:
			if dst, err = j.freeName(dst); err != nil {
				return false, err
			}
		case Replace:
			replace, mode = true, old.Mode().Perm()
		}
	case !errors.Is(err, fs.ErrNotExist):
		return false, err
	}

	in, err := j.Src.Open(it.src)
	if err != nil {
		return false, err
	}
	defer in.Close()

	var id [4]byte
	if _, err := rand.Read(id[:]); err != nil {
		return false, err
	}
	tmp := j.Dst.Join(j.Dst.Dir(dst), ".snet-"+hex.EncodeToString(id[:])+".part")
	out, err := j.Dst.Create(tmp)
	if err != nil {
		return false, err
	}
	moved := false
	defer func() {
		if !moved {
			if e := j.Dst.Remove(tmp); e != nil && !errors.Is(e, fs.ErrNotExist) && err != nil {
				err = fmt.Errorf("%w (left behind: %s)", err, tmp)
			}
		}
	}()

	n, err := pump(ctx, in, out, func(n int) {
		p.set(func(s *Snapshot) { s.FileDone += int64(n); s.Done += int64(n) })
	})
	if err == nil {
		if e := out.Sync(); e != nil && !errors.Is(e, sftp.ErrSSHFxOpUnsupported) {
			err = e
		}
	}
	if e := out.Close(); err == nil {
		err = e
	}
	if ctx.Err() != nil {
		return false, context.Canceled
	}
	if err != nil {
		return false, err
	}
	fi, err := j.Dst.Stat(tmp)
	if err != nil {
		return false, err
	}
	if fi.Size() != n || n < it.info.Size() {
		return false, fmt.Errorf("incomplete: %d of %d bytes arrived", min(fi.Size(), n), it.info.Size())
	}
	if err := j.Dst.Chmod(tmp, mode); err != nil && replace {
		return false, fmt.Errorf("could not keep its permissions: %w", err)
	}
	j.Dst.Chtimes(tmp, it.info.ModTime()) // nice to have
	if replace {
		err = j.Dst.Replace(tmp, dst)
	} else {
		err = j.Dst.Move(tmp, dst)
	}
	moved = err == nil
	return moved, err
}

// freeName turns a.txt into a.1.txt, a.2.txt and so on.
func (j Job) freeName(dst string) (string, error) {
	dir, base := j.Dst.Dir(dst), j.Dst.Base(dst)
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if stem == "" { // .bashrc
		stem, ext = base, ""
	}
	for i := 1; i < 10000; i++ {
		p := j.Dst.Join(dir, fmt.Sprintf("%s.%d%s", stem, i, ext))
		if _, err := j.Dst.Lstat(p); errors.Is(err, fs.ErrNotExist) {
			return p, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", errors.New("no free name left")
}

type meter struct {
	ctx context.Context
	r   io.Reader
	w   io.Writer
	add func(int)
}

func (m meter) Read(b []byte) (int, error) {
	if err := m.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := m.r.Read(b)
	m.add(n)
	return n, err
}

func (m meter) Write(b []byte) (int, error) {
	if err := m.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := m.w.Write(b)
	m.add(n)
	return n, err
}

// pump uses sftp's parallel requests in whichever direction has them; one at a time is slow over distance.
func pump(ctx context.Context, in, out fsys.File, add func(int)) (int64, error) {
	if src, ok := in.(*sftp.File); ok {
		return src.WriteTo(meter{ctx: ctx, w: out, add: add})
	}
	if dst, ok := out.(*sftp.File); ok {
		return dst.ReadFromWithConcurrency(meter{ctx: ctx, r: in, add: add}, 64)
	}
	return io.Copy(meter{ctx: ctx, w: out, add: add}, struct{ io.Reader }{in})
}
