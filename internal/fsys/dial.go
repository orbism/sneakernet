package fsys

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/orbism/sneakernet/internal/hosts"
	"github.com/pkg/sftp"
)

// ErrNeedsYou means ssh wants to ask something: a password, a passphrase, or whether to trust a new host.
var ErrNeedsYou = errors.New("needs a password or your OK")

// Conn is a live sftp session carried by the system's own ssh.
type Conn struct {
	Remote
	cmd  *exec.Cmd
	once sync.Once
	done chan struct{}
}

// stderrTap keeps the end of what ssh says, and can show it live while ssh is asking questions.
type stderrTap struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	live io.Writer
}

func (t *stderrTap) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.buf.Len() < 64<<10 {
		t.buf.Write(p)
	}
	if t.live != nil {
		t.live.Write(p)
	}
	return len(p), nil
}

func (t *stderrTap) quiet() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.live = nil
	return t.buf.String()
}

// Dial starts ssh and opens sftp over it. With tty nil ssh may not ask anything
// and ErrNeedsYou comes back if it had to; otherwise its questions go to the terminal.
func Dial(h hosts.Host, tty io.Writer) (*Conn, error) {
	if err := hosts.CheckDest(h.Dest); err != nil {
		return nil, err
	}
	args := []string{"-o", "RemoteCommand=none", "-o", "RequestTTY=no", "-o", "ClearAllForwardings=yes",
		"-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3"}
	if tty == nil {
		args = append(args, "-o", "BatchMode=yes", "-o", "ConnectTimeout=10")
	}
	args = append(append(args, h.Args...), "-s", "--", h.Dest, "sftp")
	cmd := exec.Command("ssh", args...)
	tap := &stderrTap{live: tty}
	cmd.Stderr = tap
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("could not start ssh: %w", err)
	}
	c, err := sftp.NewClientPipe(out, in, sftp.UseConcurrentWrites(true))
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return nil, explain(tap.quiet(), err)
	}
	tap.quiet()
	conn := &Conn{Remote: Remote{c}, cmd: cmd, done: make(chan struct{})}
	go func() {
		c.Wait()
		conn.Close()
		close(conn.done)
	}()
	return conn, nil
}

// Done is closed when the connection ends, for whatever reason.
func (c *Conn) Done() <-chan struct{} { return c.done }

func (c *Conn) Close() {
	c.once.Do(func() {
		c.C.Close()
		t := time.AfterFunc(2*time.Second, func() { c.cmd.Process.Kill() })
		c.cmd.Wait()
		t.Stop()
	})
}

func explain(stderr string, err error) error {
	has := func(s string) bool { return strings.Contains(stderr, s) }
	switch {
	case has("IDENTIFICATION HAS CHANGED"):
		return errors.New("host key changed since last time. Not connecting. Check with the host's owner, then run ssh by hand")
	case has("Host key verification failed"), has("Permission denied"), has("Too many authentication failures"):
		return ErrNeedsYou
	case has("Could not resolve hostname"):
		return errors.New("no host by that name")
	case has("subsystem request failed"):
		return errors.New("logged in, but this host has no file access (sftp is off)")
	}
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	if strings.HasPrefix(last, "ssh: connect to host") {
		last = last[strings.LastIndex(last, ": ")+2:] // just the reason
	}
	if last != "" {
		return errors.New(last)
	}
	return fmt.Errorf("could not connect: %w", err)
}
