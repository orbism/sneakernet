// Package fsys gives the local disk and a remote host the same small set of file operations.
package fsys

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/pkg/sftp"
)

var ErrExists = errors.New("something with that name already exists")

type File interface {
	io.Reader
	io.Writer
	io.Closer
	Sync() error
}

type FS interface {
	ReadDir(p string) ([]fs.FileInfo, error)
	Stat(p string) (fs.FileInfo, error)
	Lstat(p string) (fs.FileInfo, error)
	Open(p string) (File, error)
	Create(p string) (File, error) // private, and fails if p exists
	Move(from, to string) error    // fails if to exists
	Replace(from, to string) error // swaps from in over to
	Mkdir(p string) error
	Remove(p string) error // one file, link or empty folder
	RemoveAll(p string) error
	Chmod(p string, m fs.FileMode) error
	Chtimes(p string, t time.Time) error
	RealPath(p string) (string, error)
	Join(dir, name string) string
	Dir(p string) string
	Base(p string) string
}

// ---- this machine

type Local struct{}

func (Local) ReadDir(p string) ([]fs.FileInfo, error) {
	es, err := os.ReadDir(p)
	if err != nil {
		return nil, err
	}
	out := make([]fs.FileInfo, 0, len(es))
	for _, e := range es {
		if fi, err := e.Info(); err == nil { // gone since listing: leave it out
			out = append(out, fi)
		}
	}
	return out, nil
}
func (Local) Stat(p string) (fs.FileInfo, error)  { return os.Stat(p) }
func (Local) Lstat(p string) (fs.FileInfo, error) { return os.Lstat(p) }
func (Local) Open(p string) (File, error)         { return os.Open(p) }
func (Local) Create(p string) (File, error) {
	return os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
}

func (Local) Move(from, to string) error {
	a, err := os.Lstat(from)
	if err != nil {
		return err
	}
	b, err := os.Lstat(to)
	if err == nil && !os.SameFile(a, b) { // same file: only its letter case changes
		return ErrExists
	}
	if err != nil && a.Mode().IsRegular() {
		// A hard link fails if the name was taken a moment ago; a rename would overwrite.
		switch err := os.Link(from, to); {
		case err == nil:
			return os.Remove(from)
		case errors.Is(err, fs.ErrExist):
			return ErrExists
		}
	}
	return os.Rename(from, to)
}
func (Local) Replace(from, to string) error       { return os.Rename(from, to) }
func (Local) Mkdir(p string) error                { return os.Mkdir(p, 0o755) }
func (Local) Remove(p string) error               { return os.Remove(p) }
func (Local) RemoveAll(p string) error            { return os.RemoveAll(p) }
func (Local) Chmod(p string, m fs.FileMode) error { return os.Chmod(p, m) }
func (Local) Chtimes(p string, t time.Time) error { return os.Chtimes(p, t, t) }
func (Local) RealPath(p string) (string, error) {
	p, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(p)
}
func (Local) Join(d, n string) string { return filepath.Join(d, n) }
func (Local) Dir(p string) string     { return filepath.Dir(p) }
func (Local) Base(p string) string    { return filepath.Base(p) }

// ---- a host over sftp

type Remote struct{ C *sftp.Client }

func (r Remote) ReadDir(p string) ([]fs.FileInfo, error) { return r.C.ReadDir(p) }
func (r Remote) Stat(p string) (fs.FileInfo, error)      { return r.C.Stat(p) }
func (r Remote) Lstat(p string) (fs.FileInfo, error)     { return r.C.Lstat(p) }
func (r Remote) Open(p string) (File, error)             { return r.C.Open(p) }
func (r Remote) Create(p string) (File, error) {
	f, err := r.C.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return nil, err
	}
	f.Chmod(0o600) // before any contents arrive; some servers refuse, which is fine
	return f, nil
}

func (r Remote) Move(from, to string) error {
	if _, err := r.C.Lstat(to); err == nil {
		return ErrExists
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return r.C.Rename(from, to) // sftp's plain rename does not overwrite
}

func (r Remote) Replace(from, to string) error {
	if _, ok := r.C.HasExtension("posix-rename@openssh.com"); ok {
		return r.C.PosixRename(from, to)
	}
	// Old servers cannot swap in one step: set the old file aside, and put it back on failure.
	old := from + ".old"
	if err := r.C.Rename(to, old); err != nil {
		return err
	}
	if err := r.C.Rename(from, to); err != nil {
		if back := r.C.Rename(old, to); back != nil {
			return errors.Join(err, errors.New("the original is safe at "+old))
		}
		return err
	}
	return r.C.Remove(old)
}

func (r Remote) Mkdir(p string) error { return r.C.Mkdir(p) }
func (r Remote) Remove(p string) error {
	fi, err := r.C.Lstat(p)
	if err != nil {
		return err
	}
	if fi.IsDir() {
		return r.C.RemoveDirectory(p)
	}
	return r.C.Remove(p)
}

func (r Remote) RemoveAll(p string) error {
	fi, err := r.C.Lstat(p) // links are removed, never followed
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return r.C.Remove(p)
	}
	es, err := r.C.ReadDir(p)
	if err != nil {
		return err
	}
	for _, e := range es {
		if err := r.RemoveAll(path.Join(p, e.Name())); err != nil {
			return err
		}
	}
	return r.C.RemoveDirectory(p)
}
func (r Remote) Chmod(p string, m fs.FileMode) error { return r.C.Chmod(p, m) }
func (r Remote) Chtimes(p string, t time.Time) error { return r.C.Chtimes(p, t, t) }
func (r Remote) RealPath(p string) (string, error)   { return r.C.RealPath(p) }
func (r Remote) Join(d, n string) string             { return path.Join(d, n) }
func (r Remote) Dir(p string) string                 { return path.Dir(p) }
func (r Remote) Base(p string) string                { return path.Base(p) }
