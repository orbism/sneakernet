// Package config stores sneakernet's own settings. It never touches the files hosts are read from.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/orbism/sneakernet/internal/hosts"
)

const (
	Ask      = "ask"
	Skip     = "skip"
	KeepBoth = "keep both"
)

type Config struct {
	Sources    []string     `json:"sources"`          // files to read hosts from
	Hidden     []string     `json:"hidden,omitempty"` // hosts found there but not wanted
	Saved      []hosts.Host `json:"saved,omitempty"`  // addresses typed by hand
	LocalStart string       `json:"local_start"`      // first folder shown on this machine
	OnExists   string       `json:"if_file_exists"`   // ask, skip or keep both
}

func Path() (string, error) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(dir) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "sneakernet", "config.json"), nil
}

// Load returns found=false when there is no config yet. A damaged file is an
// error, so that it is never silently replaced.
func Load() (c Config, found bool, err error) {
	c.OnExists = Ask
	p, err := Path()
	if err != nil {
		return c, false, err
	}
	data, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return c, false, nil
	}
	if err != nil {
		return c, false, err
	}
	if err := json.Unmarshal(data, &c); err != nil {
		return c, false, fmt.Errorf("%s is damaged: %w\nFix it, or move it away to run setup again", p, err)
	}
	if c.OnExists != Skip && c.OnExists != KeepBoth {
		c.OnExists = Ask
	}
	return c, true, nil
}

// Save writes to a new file and swaps it in, so a crash cannot leave half a config.
func (c Config) Save() error {
	p, err := Path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if real, err := filepath.EvalSymlinks(p); err == nil {
		p = real // keep a symlinked dotfile a symlink
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".config-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(append(data, '\n'))
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}
