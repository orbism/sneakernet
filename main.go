// Command snet copies files to and from ssh hosts in a retro terminal interface.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"

	"github.com/orbism/sneakernet/internal/ui"
)

var version = "0.1.0"

const usage = `sneakernet %s   copy files over ssh, in your terminal

  snet              open, with your own aliases and ssh hosts listed
  snet thebox       open and connect to a host by name
  snet user@host    open and connect to an address
  snet --setup      choose again which files and hosts to use
  snet --version
`

func main() {
	setup := flag.Bool("setup", false, "")
	show := flag.Bool("version", false, "")
	flag.Usage = func() { fmt.Fprintf(os.Stderr, usage, version) }
	flag.Parse()
	if *show {
		fmt.Println("sneakernet", version)
		return
	}
	if flag.NArg() > 1 {
		flag.Usage()
		os.Exit(2)
	}
	if _, err := exec.LookPath("ssh"); err != nil {
		fail("ssh is not installed, and sneakernet needs it")
	}
	if err := ui.Run(version, flag.Arg(0), *setup); err != nil {
		fail(err)
	}
}

func fail(v any) {
	fmt.Fprintln(os.Stderr, "snet:", v)
	os.Exit(1)
}
