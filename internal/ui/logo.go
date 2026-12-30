package ui

import (
	_ "embed"
	"encoding/json"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// art is a picture made of block characters. Ink and Paper give each character's two
// light levels as a hex digit, from 0 (background) to f, so any theme can colour it.
type art struct{ Shape, Ink, Paper []string }

//go:embed sneakers.json
var sneakerData []byte

// sneakers is a pair standing still, and one full cycle of them walking to the right.
var sneakers = func() (s struct {
	Still art
	Walk  []art
}) {
	if err := json.Unmarshal(sneakerData, &s); err != nil {
		panic(err)
	}
	return s
}()

const (
	walkPace  = 110 * time.Millisecond
	walkAfter = 2 * time.Second // quick copies are over before anyone sees them
	walkHome  = -4              // where the first step lines up with the standing pair
)

type walkMsg struct{}

// stroll is where the pair is on the top bar while a long copy runs.
type stroll struct {
	on    bool
	frame int
	x     int
	away  bool // has left the right edge and is coming round again
}

// shaded is false when the terminal has too few colours to draw the sneakers.
func shaded() bool {
	p := lipgloss.ColorProfile()
	return p == termenv.TrueColor || p == termenv.ANSI256
}

func (a *app) barRows() int {
	if shaded() {
		return len(sneakers.Still.Shape)
	}
	return 1
}

func walkTick() tea.Cmd {
	return tea.Tick(walkPace, func(time.Time) tea.Msg { return walkMsg{} })
}

// startWalk sets the pair off once a copy has been running for a while.
func (a *app) startWalk() tea.Cmd {
	if !shaded() || a.walk.on || a.job == nil || time.Since(a.job.began) < walkAfter {
		return nil
	}
	a.walk = stroll{on: true, x: walkHome}
	return walkTick()
}

// stepWalk moves them on. When the copies are done they finish the lap and stop at home.
func (a *app) stepWalk() tea.Cmd {
	if !shaded() || !a.walk.on {
		a.walk = stroll{}
		return nil
	}
	w := &a.walk
	w.frame = (w.frame + 1) % len(sneakers.Walk)
	w.x++
	if w.x > a.w {
		w.x, w.away = -len(sneakers.Walk[0].Ink[0]), true
	}
	if w.away && w.x >= walkHome {
		if w.away = false; a.job == nil {
			a.walk = stroll{}
			return nil
		}
	}
	return walkTick()
}

// bar draws the top lines, w wide: the sneakers, with the title and link behind them.
func (a *app) bar(title, link string, w int) []string {
	type spot struct {
		r          rune
		ink, paper byte // light levels, or 0 and a style for text
		text       *lipgloss.Style
	}
	ok := shaded()
	rows := make([][]spot, a.barRows())
	for y := range rows {
		rows[y] = make([]spot, w)
		for x := range rows[y] {
			rows[y][x] = spot{r: ' ', ink: '0', paper: '0'}
		}
	}
	at := 0
	if ok {
		at = len(sneakers.Still.Ink[0]) + 2
	}
	last := rows[len(rows)-1]
	write := func(x int, text string, st *lipgloss.Style) {
		for i, r := range []rune(text) {
			if x+i >= 0 && x+i < w {
				last[x+i] = spot{r: r, text: st}
			}
		}
	}
	link = cellRight(link, w-at-len(title)-2)
	write(at, title, &a.th.bright)
	write(w-lipgloss.Width(link), link, &a.th.text)
	if ok {
		pic, x0 := sneakers.Still, 0
		if a.walk.on {
			pic, x0 = sneakers.Walk[a.walk.frame%len(sneakers.Walk)], a.walk.x
		}
		for y, row := range pic.Shape {
			for x, r := range []rune(row) {
				p := spot{r: r, ink: pic.Ink[y][x], paper: pic.Paper[y][x]}
				if x0+x >= 0 && x0+x < w && (r != ' ' || p.paper != '0') {
					rows[y][x0+x] = p
				}
			}
		}
	}
	level := func(c byte) lipgloss.Color { return a.th.shades[strings.IndexByte("0123456789abcdef", c)] }
	out := make([]string, len(rows))
	for y, row := range rows {
		var line strings.Builder
		for x := 0; x < w; {
			p, end := row[x], x
			var run []rune
			for end < w && row[end].ink == p.ink && row[end].paper == p.paper && row[end].text == p.text {
				run = append(run, row[end].r)
				end++
			}
			st := p.text
			if st == nil {
				c := lipgloss.NewStyle().Foreground(level(p.ink)).Background(level(p.paper))
				st = &c
			}
			line.WriteString(st.Render(string(run)))
			x = end
		}
		out[y] = line.String()
	}
	return out
}
