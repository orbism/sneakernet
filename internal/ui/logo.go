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

// sneakers is a pair standing still, and one full cycle of them walking to the right.
type sneakers struct {
	Still art
	Walk  []art
}

//go:embed sneakers.json
var sneakerData []byte

var bigSneakers, smallSneakers = func() (sneakers, sneakers) {
	var d struct{ Big, Small sneakers }
	if err := json.Unmarshal(sneakerData, &d); err != nil {
		panic(err)
	}
	return d.Big, d.Small
}()

const (
	walkPace  = 110 * time.Millisecond
	walkAfter = 2 * time.Second // quick copies are over before anyone sees them
)

type walkMsg struct{}

// stroll is where the pair is on the top bar while a long copy runs.
type stroll struct {
	on    bool
	frame int
	x     int
	away  bool // has left the right edge and is coming round again
}

// pair picks the sneakers that suit the window: none if there are too few colours to shade them.
func (a *app) pair() (s sneakers, stride, start int, ok bool) {
	if p := lipgloss.ColorProfile(); p != termenv.TrueColor && p != termenv.ANSI256 {
		return s, 0, 0, false
	}
	if a.h < 28 {
		return smallSneakers, 1, -6, true
	}
	return bigSneakers, 2, -10, true
}

func (a *app) barRows() int {
	if s, _, _, ok := a.pair(); ok {
		return len(s.Still.Shape)
	}
	return 1
}

func walkTick() tea.Cmd {
	return tea.Tick(walkPace, func(time.Time) tea.Msg { return walkMsg{} })
}

// startWalk sets the pair off once a copy has been running for a while.
func (a *app) startWalk() tea.Cmd {
	_, _, start, ok := a.pair()
	if !ok || a.walk.on || a.job == nil || time.Since(a.job.began) < walkAfter {
		return nil
	}
	a.walk = stroll{on: true, x: start}
	return walkTick()
}

// stepWalk moves them on. When the copies are done they finish the lap and stop at home.
func (a *app) stepWalk() tea.Cmd {
	s, stride, start, ok := a.pair()
	if !ok || !a.walk.on {
		a.walk = stroll{}
		return nil
	}
	w := &a.walk
	w.frame = (w.frame + 1) % len(s.Walk)
	w.x += stride
	if w.x > a.w {
		w.x, w.away = -len(s.Walk[0].Ink[0]), true
	}
	if w.away && w.x >= start {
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
	s, _, _, ok := a.pair()
	rows := make([][]spot, a.barRows())
	for y := range rows {
		rows[y] = make([]spot, w)
		for x := range rows[y] {
			rows[y][x] = spot{r: ' ', ink: '0', paper: '0'}
		}
	}
	at := 0
	if ok {
		at = len(s.Still.Ink[0]) + 2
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
		pic, x0 := s.Still, 0
		if a.walk.on {
			pic, x0 = s.Walk[a.walk.frame%len(s.Walk)], a.walk.x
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
