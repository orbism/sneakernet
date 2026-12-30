package hosts

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

const home = "/home/me"

func TestShellAliases(t *testing.T) {
	src := `
export X=1
alias thebox="ssh -i ~/.ssh/id_box deploy@192.0.2.10"
# alias old="ssh -i ~/.ssh/id_box -p 2200 deploy@192.0.2.11"
  alias port='ssh -p2222 -i "$HOME/.ssh/my key" pi@192.0.2.50' # kitchen
alias opts="TERM=xterm ssh -tA -o ConnectTimeout=5 -L 80:x:80 box uptime"
alias ll="ls -la"
alias sneaky="ssh $(whoami)@host"
alias chain="ssh a@b; rm -rf /"
alias a='ssh x@one' b='ssh x@two'
alias later="ssh late@host -p 99"
alias bad="ssh -oProxyCommand=x"
`
	want := []Host{
		{Name: "thebox", Dest: "deploy@192.0.2.10", Args: []string{"-i", home + "/.ssh/id_box"}},
		{Name: "port", Dest: "pi@192.0.2.50", Args: []string{"-p", "2222", "-i", home + "/.ssh/my key"}},
		{Name: "opts", Dest: "box", Args: []string{"-A", "-o", "ConnectTimeout=5"}},
		{Name: "a", Dest: "x@one"},
		{Name: "b", Dest: "x@two"},
		{Name: "later", Dest: "late@host", Args: []string{"-p", "99"}},
	}
	got := parseShell(src, "", home)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
	if a := got[1].Address(); a != "pi@192.0.2.50:2222" {
		t.Fatal(a)
	}
}

func TestConfig(t *testing.T) {
	h := t.TempDir()
	os.MkdirAll(filepath.Join(h, ".ssh"), 0o700)
	os.WriteFile(filepath.Join(h, ".ssh/extra"), []byte("Host nas\n User sam\n"), 0o600)
	p := filepath.Join(h, ".ssh/config")
	os.WriteFile(p, []byte("Include extra\nHost *\n AddKeysToAgent yes\nHost pi kitchen\n HostName 192.0.2.5\n User=pi\n Port 2222\nHost github.com\n User git\n"), 0o600)
	got, err := Load(p, h)
	if err != nil {
		t.Fatal(err)
	}
	var s []string
	for _, x := range got {
		s = append(s, x.Name+" "+x.Address())
	}
	want := []string{"nas sam@nas", "pi pi@192.0.2.5:2222", "kitchen pi@192.0.2.5:2222", "github.com git@github.com"}
	if !reflect.DeepEqual(s, want) {
		t.Fatalf("%q", s)
	}
	if !got[3].GitOnly() || got[0].GitOnly() {
		t.Fatal("GitOnly")
	}
}

func TestFromAddress(t *testing.T) {
	for _, bad := range [][3]string{{"", "", ""}, {"-oProxyCommand=x", "", ""}, {"a b", "", ""}, {"a@b", "0", ""}, {"a@b", "x", ""}, {"a@b", "", "/no/such/key"}} {
		if _, err := FromAddress(bad[0], bad[1], bad[2], home); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	h, err := FromAddress("me@host:2200", "", "", home)
	if err != nil || h.Dest != "me@host" || h.Address() != "me@host:2200" {
		t.Fatal(h, err)
	}
}
