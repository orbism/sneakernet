// Package hosts finds ssh destinations in shell startup files and ssh configs.
// Files are only read, never run.
package hosts

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Host is one place to connect to. Args go to ssh before Dest.
type Host struct {
	Name  string   `json:"name"`
	Dest  string   `json:"dest"`
	Args  []string `json:"args,omitempty"`
	Start string   `json:"start,omitempty"` // folder to open first
	From  string   `json:"-"`               // file it was found in
	Shown string   `json:"-"`               // address for display when Dest is an ssh config name
}

func (h Host) Address() string {
	if h.Shown != "" {
		return h.Shown
	}
	addr := h.Dest
	for i := 0; i+1 < len(h.Args); i++ {
		switch h.Args[i] {
		case "-l":
			if !strings.Contains(addr, "@") {
				addr = h.Args[i+1] + "@" + addr
			}
		case "-p":
			addr += ":" + h.Args[i+1]
		}
	}
	return addr
}

// GitOnly guesses that a host only serves git, so has no files to browse.
func (h Host) GitOnly() bool {
	a := h.Address()
	if strings.HasPrefix(a, "git@") {
		return true
	}
	for _, s := range []string{"github.com", "gitlab.com", "bitbucket.org"} {
		if strings.Contains(a, s) {
			return true
		}
	}
	return false
}

// Candidates lists the usual files in home that exist.
func Candidates(home string) []string {
	var out []string
	for _, n := range []string{".zshrc", ".zprofile", ".zshenv", ".zsh_aliases", ".aliases",
		".bashrc", ".bash_profile", ".bash_aliases", ".profile", ".ssh/config"} {
		p := filepath.Join(home, n)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			out = append(out, p)
		}
	}
	return out
}

// Load reads one file, as an ssh config or as a shell file.
func Load(path, home string) ([]Host, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if isSSHConfig(path, string(data)) {
		return parseConfig(path, home, 0)
	}
	return parseShell(string(data), path, home), nil
}

// LoadAll reads every file. The first host with a given name wins.
func LoadAll(paths []string, home string) (all []Host, problems []error) {
	seen := map[string]bool{}
	for _, p := range paths {
		hs, err := Load(p, home)
		if err != nil {
			problems = append(problems, err)
		}
		for _, h := range hs {
			if !seen[h.Name] {
				seen[h.Name] = true
				all = append(all, h)
			}
		}
	}
	return
}

func isSSHConfig(path, data string) bool {
	if filepath.Base(filepath.Dir(path)) == ".ssh" {
		return true
	}
	for _, l := range strings.Split(data, "\n") {
		if k, _ := directive(l); k == "host" {
			return true
		}
	}
	return false
}

func parseShell(data, from, home string) []Host {
	data = strings.ReplaceAll(data, "\\\n", "")
	var out []Host
	for _, line := range strings.Split(data, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "alias") {
			continue
		}
		w, _ := words(line, home, true)
		if len(w) < 2 || w[0] != "alias" {
			continue
		}
		for _, def := range w[1:] {
			name, cmd, ok := strings.Cut(def, "=")
			if !ok || name == "" {
				continue
			}
			if h, err := ParseSSH(cmd, home); err == nil {
				h.Name, h.From = name, from
				out = append(out, h)
			}
		}
	}
	return out
}

var (
	errNotSSH  = errors.New("not an ssh command")
	errComplex = errors.New("too complex to read safely")
)

// Options of ssh that take a value, and the ones worth keeping for file copies.
const (
	withValue = "BbcDEeFIiJLlmOoPpQRSWw"
	keepValue = "BbcFIiJlmop"
	keepFlag  = "46AaCKk"
)

// ParseSSH reads a command such as: ssh -i ~/.ssh/key -p 22 me@host
func ParseSSH(cmd, home string) (Host, error) {
	w, err := words(cmd, home, false)
	if err != nil {
		return Host{}, err
	}
	for len(w) > 0 && strings.Contains(w[0], "=") {
		w = w[1:] // TERM=xterm ssh ...
	}
	if len(w) == 0 || filepath.Base(w[0]) != "ssh" {
		return Host{}, errNotSSH
	}
	w = w[1:]
	var h Host
	for len(w) > 0 {
		a := w[0]
		if a == "--" {
			w = w[1:]
			if h.Dest == "" && len(w) > 0 {
				h.Dest = w[0]
			}
			break
		}
		if len(a) < 2 || a[0] != '-' {
			if h.Dest != "" {
				break // a remote command, not needed here
			}
			h.Dest, w = a, w[1:]
			continue
		}
		w = w[1:]
		for i := 1; i < len(a); i++ {
			c := a[i : i+1]
			if !strings.Contains(withValue, c) {
				if strings.Contains(keepFlag, c) {
					h.Args = append(h.Args, "-"+c)
				}
				continue
			}
			v := a[i+1:]
			if v == "" {
				if len(w) == 0 {
					return Host{}, errNotSSH
				}
				v, w = w[0], w[1:]
			}
			if strings.Contains(keepValue, c) {
				h.Args = append(h.Args, "-"+c, v)
			}
			break
		}
	}
	return h, CheckDest(h.Dest)
}

// CheckDest rejects text that ssh could mistake for an option.
func CheckDest(d string) error {
	if d == "" || d[0] == '-' || strings.ContainsAny(d, " \t\r\n") {
		return errors.New("address should look like user@host")
	}
	return nil
}

// FromAddress builds a host from what a person types: user@host, host:port or a whole ssh command.
func FromAddress(addr, port, key, home string) (Host, error) {
	addr, port, key = strings.TrimSpace(addr), strings.TrimSpace(port), strings.TrimSpace(key)
	h := Host{Dest: addr}
	if strings.HasPrefix(addr, "ssh ") {
		var err error
		if h, err = ParseSSH(addr, home); err != nil {
			return h, err
		}
	} else if !strings.Contains(addr, "://") && strings.Count(addr, ":") == 1 {
		var p string
		h.Dest, p, _ = strings.Cut(addr, ":")
		if port == "" {
			port = p
		}
	}
	if err := CheckDest(h.Dest); err != nil {
		return h, err
	}
	if port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return h, errors.New("port should be a number from 1 to 65535")
		}
		h.Args = append([]string{"-p", port}, h.Args...)
	}
	if key != "" {
		key = Expand(key, home)
		if _, err := os.Stat(key); err != nil {
			return h, errors.New("no key file at " + key)
		}
		h.Args = append(h.Args, "-i", key)
	}
	h.Name = h.Dest
	return h, nil
}

// Expand turns a leading ~ into the home folder.
func Expand(p, home string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		return home + p[1:]
	}
	return p
}

// words splits like a shell would, knowing only quotes, backslashes, ~ and $HOME.
// Anything cleverer is an error, except that with stop set, ; | & end the line.
func words(s, home string, stop bool) ([]string, error) {
	var out []string
	var cur strings.Builder
	in, quote := false, byte(0)
	flush := func() {
		if in {
			out = append(out, cur.String())
			cur.Reset()
			in = false
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			} else {
				cur.WriteByte(c)
			}
		case c == '$':
			rest := s[i:]
			n := 0
			if strings.HasPrefix(rest, "${HOME}") {
				n = 7
			} else if strings.HasPrefix(rest, "$HOME") && (len(rest) == 5 || !nameByte(rest[5])) {
				n = 5
			}
			if n == 0 {
				return out, errComplex
			}
			cur.WriteString(home)
			in = true
			i += n - 1
		case c == '`':
			return out, errComplex
		case c == '\\' && i+1 < len(s):
			i++
			if quote == '"' && !strings.ContainsRune("\"\\$`", rune(s[i])) {
				cur.WriteByte('\\')
			}
			cur.WriteByte(s[i])
			in = true
		case quote == '"':
			if c == '"' {
				quote = 0
			} else {
				cur.WriteByte(c)
			}
		case c == '\'' || c == '"':
			quote, in = c, true
		case c == ' ' || c == '\t' || c == '\r':
			flush()
		case c == '#' && !in:
			return out, nil
		case strings.IndexByte(";|&<>()", c) >= 0:
			flush()
			if stop {
				return out, nil
			}
			return out, errComplex
		case c == '~' && !in && (i+1 == len(s) || s[i+1] == '/' || s[i+1] == ' '):
			cur.WriteString(home)
			in = true
		default:
			cur.WriteByte(c)
			in = true
		}
	}
	if quote != 0 {
		return out, errComplex
	}
	flush()
	return out, nil
}

func nameByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// directive splits an ssh config line: "Key value" or "Key=value".
func directive(line string) (key, value string) {
	line = strings.TrimSpace(line)
	if line == "" || line[0] == '#' {
		return "", ""
	}
	i := strings.IndexAny(line, " \t=")
	if i < 0 {
		return strings.ToLower(line), ""
	}
	return strings.ToLower(line[:i]), strings.Trim(strings.TrimLeft(line[i:], " \t="), "\"")
}

func parseConfig(path, home string, depth int) ([]Host, error) {
	if depth > 8 {
		return nil, errors.New("too many nested Include lines in " + path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []Host
	var names []string
	var hostname, user, port string
	flush := func() {
		for _, n := range names {
			addr := hostname
			if addr == "" {
				addr = n
			}
			addr = strings.ReplaceAll(addr, "%h", n)
			if user != "" {
				addr = user + "@" + addr
			}
			if port != "" && port != "22" {
				addr += ":" + port
			}
			out = append(out, Host{Name: n, Dest: n, From: path, Shown: addr})
		}
		names, hostname, user, port = nil, "", "", ""
	}
	first := func(dst *string, v string) {
		if *dst == "" {
			*dst = v
		}
	}
	for _, line := range strings.Split(string(data), "\n") {
		k, v := directive(line)
		switch k {
		case "host":
			flush()
			for _, n := range strings.Fields(v) {
				n = strings.Trim(n, "\"")
				if !strings.ContainsAny(n, "*?!") && CheckDest(n) == nil {
					names = append(names, n)
				}
			}
		case "match":
			flush()
		case "hostname":
			first(&hostname, v)
		case "user":
			first(&user, v)
		case "port":
			first(&port, v)
		case "include":
			for _, pat := range strings.Fields(v) {
				pat = Expand(strings.Trim(pat, "\""), home)
				if !filepath.IsAbs(pat) {
					pat = filepath.Join(home, ".ssh", pat)
				}
				files, _ := filepath.Glob(pat)
				for _, f := range files {
					more, err := parseConfig(f, home, depth+1)
					if err != nil {
						return out, err
					}
					out = append(out, more...)
				}
			}
		}
	}
	flush()
	return out, nil
}
