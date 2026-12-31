package ui

import (
	"fmt"
	"math"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// The intro is the orbtech knot turning while a laser etches the app's name and
// "by orbtech.io" below it. The knot is a port of lib/knotlogo.ts from orbtech.io: the same
// tube, light and inks, in half blocks. The etching is modelled on the laseretch effect of
// TerminalTextEffects (MIT, github.com/ChrisBuilds/terminaltexteffects).

const (
	brand     = "orbtech.io"
	byline    = "by " + brand
	introPace = 33 * time.Millisecond
	introFace = 2400 * time.Millisecond // when the knot looks straight at you
	introSkip = 3 * time.Second         // enter works from here on
	introEnd  = 7 * time.Second
	introLoop = 9 * time.Second // one whole tumble

	etchName = .5 // seconds: the name starts, then the byline starts and ends
	etchBy   = 2.
	etchDone = 2.8
	cooling  = .8
)

type ink [3]float64

var (
	inkLit    = ink{255, 138, 76}
	inkMid    = ink{210, 95, 40}
	inkShadow = ink{77, 107, 255}
	inkNight  = ink{9, 11, 17}
	inkLaser  = ink{255, 250, 240}
	inkGlow   = ink{255, 230, 128} // just etched
	inkEmber  = ink{255, 123, 0}
)

func (a ink) to(b ink, k float64) ink {
	k = max(0, min(1, k))
	for i := range a {
		a[i] += (b[i] - a[i]) * k
	}
	return a
}

func (a ink) color() lipgloss.Color {
	return lipgloss.Color(fmt.Sprintf("#%02x%02x%02x", int(a[0]+.5), int(a[1]+.5), int(a[2]+.5)))
}

type introMsg struct{}

func still() bool { return os.Getenv("REDUCE_MOTION") != "" }

func introTick() tea.Cmd {
	return tea.Tick(introPace, func(time.Time) tea.Msg { return introMsg{} })
}

type v3 [3]float64

type point struct{ at, normal v3 }

// tube is the surface of a trefoil knot.
var tube = func() (out []point) {
	const ni, nj, thick = 420, 16, .62
	at := func(t float64) v3 {
		return v3{math.Sin(t) + 2*math.Sin(2*t), math.Cos(t) - 2*math.Cos(2*t), -math.Sin(3 * t)}
	}
	unit := func(v v3) v3 {
		l := math.Sqrt(v[0]*v[0] + v[1]*v[1] + v[2]*v[2])
		return v3{v[0] / l, v[1] / l, v[2] / l}
	}
	cross := func(a, b v3) v3 {
		return v3{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
	}
	for i := 0; i < ni; i++ {
		t := float64(i) / ni * 2 * math.Pi
		p, q := at(t), at(t+.01)
		along := unit(v3{q[0] - p[0], q[1] - p[1], q[2] - p[2]})
		a := unit(cross(along, v3{.1, .2, 1}))
		b := cross(along, a)
		for j := 0; j < nj; j++ {
			sin, cos := math.Sincos(float64(j) / nj * 2 * math.Pi)
			var pt point
			for d := range pt.at {
				pt.normal[d] = a[d]*cos + b[d]*sin
				pt.at[d] = p[d] + pt.normal[d]*thick
			}
			out = append(out, pt)
		}
	}
	return out
}()

// knot draws the tube on a grid of w by h square cells, t of the way through its tumble.
// Each cell is 0 for empty, or 1 shadow, 2 mid, 3 lit.
func knot(w, h int, t float64) []byte {
	sx, cx := math.Sincos(.22 + 2*math.Pi*t)
	sy, cy := math.Sincos(.12 + 2*math.Pi*2*t)
	sz, cz := math.Sincos(2 * math.Pi * 3 * t)
	m := [3]v3{
		{cy*cz + sy*sx*sz, -cy*sz + sy*sx*cz, sy * cx},
		{cx * sz, cx * cz, -sx},
		{-sy*cz + cy*sx*sz, sy*sz + cy*sx*cz, cy * cx},
	}
	dot := func(a, b v3) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
	sun := v3{-.4921, -.6397, .5905}
	scale := float64(h) * 4.4 / 35
	depth, light := make([]float64, w*h), make([]float64, w*h)
	for i := range depth {
		depth[i] = -99
	}
	for _, p := range tube {
		x := int(math.Floor(float64(w)/2 + dot(m[0], p.at)*scale))
		y := int(math.Floor(float64(h)/2 + dot(m[1], p.at)*scale))
		if x < 0 || y < 0 || x >= w || y >= h {
			continue
		}
		if z, k := dot(m[2], p.at), y*w+x; z > depth[k] {
			depth[k] = z
			light[k] = dot(v3{dot(m[0], p.normal), dot(m[1], p.normal), dot(m[2], p.normal)}, sun)
		}
	}
	out := make([]byte, w*h)
	for k, z := range depth {
		x, y, d := k%w, k/w, z+.9
		// A strand that passes under another stops short of it.
		under := x > 0 && depth[k-1] > d || x < w-1 && depth[k+1] > d || y > 0 && depth[k-w] > d || y < h-1 && depth[k+w] > d
		switch {
		case z < -80 || under:
		case light[k] > .62:
			out[k] = 3
		case light[k] > .3:
			out[k] = 2
		default:
			out[k] = 1
		}
	}
	return out
}

type spot struct {
	r      rune
	fg, bg ink
	bold   bool
}

type sheet struct {
	w, h int
	at   []spot
}

func (s *sheet) put(x, y int, r rune, c ink, bold bool) {
	if x >= 0 && y >= 0 && x < s.w && y < s.h {
		at := &s.at[y*s.w+x]
		at.r, at.fg, at.bold = r, c, bold
	}
}

// ink is a theme's strongest colour, for its name.
func (t theme) ink() (own ink) {
	most := -1.
	for _, st := range []lipgloss.Style{t.text, t.bright} {
		var r, g, b int
		fmt.Sscanf(fmt.Sprint(st.GetForeground()), "#%02x%02x%02x", &r, &g, &b)
		c := ink{float64(r), float64(g), float64(b)}
		if v := max(c[0], c[1], c[2]) - min(c[0], c[1], c[2]); v > most {
			own, most = c, v
		}
	}
	return own
}

func (s *sheet) empty(x, y int) bool {
	return x >= 0 && y >= 0 && x < s.w && y < s.h && s.at[y*s.w+x].r == ' '
}

// etched is the colour of something the laser passed a while ago, on its way to its own.
func etched(own ink, age float64) ink {
	k := age / cooling * 3
	switch {
	case k < 1:
		return inkLaser.to(inkGlow, k)
	case k < 2:
		return inkGlow.to(inkEmber, k-1)
	}
	return inkEmber.to(own, k-2)
}

// etch runs the laser over a line of text: a level ray from the right edge that whips up and
// down the height of the letters as it moves along them.
func (s *sheet) etch(text string, y int, own ink, bold bool, from, to, t float64) {
	row := []rune(text)
	left := (s.w - len(row)) / 2
	for i, r := range row {
		if age := t - from - float64(i)*(to-from)/float64(len(row)); age >= 0 {
			s.put(left+i, y, r, etched(own, age), bold)
		}
	}
	// The last few moments of the ray hang in the air, fainter each time.
	for back := 3; back >= 0; back-- {
		at := t - float64(back)*introPace.Seconds()
		if at < from || at >= to {
			continue
		}
		done := (at - from) / (to - from)
		whip := math.Mod(at*9, 1) // times a second, up and down
		level := int((1 - math.Abs(2*whip-1)) * 2.99)
		for x := left + int(done*float64(len(row))) + 1; x < s.w; x++ {
			far := float64(x-left) / float64(s.w-left)
			c := inkLaser.to(inkShadow, far*1.2).to(inkNight, far*.45+float64(back)*.27)
			s.put(x, y, []rune("▔─▁")[level], c, false)
		}
	}
	// Sparks fly off where it cuts, and fall.
	const sparks = 24
	for n := 0; n < sparks; n++ {
		done := float64(n) / sparks
		born := from + (to-from)*done
		age := t - born
		if age <= 0 || age > .7 {
			continue
		}
		rnd := math.Mod(math.Abs(math.Sin(float64(n)*12.9898+from)*43758.5453), 1)
		x := left + int(float64(len(row))*done+(rnd*22-7)*age)
		fall := y + int(-5*rnd*age+11*age*age)
		if fall > y && s.empty(x-1, fall) && s.empty(x, fall) && s.empty(x+1, fall) {
			s.put(x, fall, []rune("*.,'")[n%4], inkLaser.to(inkGlow, age*6).to(inkEmber, age*3-.5).to(inkNight, age*2-.5), false)
		}
	}
}

// intro draws the screen, at a time since it began. Text that never moves is for people who
// asked for less motion.
func intro(name string, own ink, w, h int, at time.Duration, still bool) string {
	s := &sheet{w, h, make([]spot, w*h)}
	for i := range s.at {
		s.at[i] = spot{r: ' ', fg: inkNight, bg: inkNight}
	}
	t := at.Seconds()
	turn := (at - introFace).Seconds() / introLoop.Seconds()
	if still {
		t, turn = max(t, etchDone+cooling), 0
	}
	rows := min(18, h-8)
	if !shaded() || rows < 8 {
		rows = 0
	}
	y := (h - rows - 6) / 2
	if rows > 0 {
		inks := [4]ink{inkNight, inkShadow, inkMid, inkLit}
		n := rows * 2
		for i, c := range knot(n, n, turn) {
			x, py := (w-n)/2+i%n, y+i/n/2
			if x < 0 || x >= w {
				continue
			}
			if cell := &s.at[py*w+x]; i/n%2 == 0 {
				cell.r, cell.fg = '▀', inks[c]
			} else {
				cell.bg = inks[c]
			}
		}
		y += rows + 1
	}

	// Sparks only land on empty space, so the byline goes down first.
	s.etch(byline, y+2, inkLit, false, etchBy, etchDone, t)
	s.etch(strings.Join(strings.Split(name, ""), " "), y, own, true, etchName, etchBy-.1, t)
	if at >= introSkip && (still || math.Mod(t-introSkip.Seconds(), 1) < .6) {
		const hint = "press enter"
		for i, r := range hint {
			s.put((w-len(hint))/2+i, y+4, r, inkShadow, false)
		}
	}
	return s.String()
}

func (s *sheet) String() string {
	var out strings.Builder
	for y := 0; y < s.h; y++ {
		row := s.at[y*s.w : (y+1)*s.w]
		for x := 0; x < s.w; {
			end := x
			var run []rune
			for end < s.w && row[end].fg == row[x].fg && row[end].bg == row[x].bg && row[end].bold == row[x].bold {
				run = append(run, row[end].r)
				end++
			}
			out.WriteString(lipgloss.NewStyle().Foreground(row[x].fg.color()).Background(row[x].bg.color()).Bold(row[x].bold).Render(string(run)))
			x = end
		}
		if y < s.h-1 {
			out.WriteByte('\n')
		}
	}
	return out.String()
}

// introStep keeps the intro going until its time is up.
func (a *app) introStep() tea.Cmd {
	if time.Since(a.began) >= introEnd {
		a.began = time.Time{}
	}
	if a.began.IsZero() {
		return nil
	}
	return introTick()
}

// introKey has the keyboard while the intro is on, so nothing typed then reaches the panes.
func (a *app) introKey(k string) tea.Cmd {
	switch {
	case k == "ctrl+c":
		return tea.Quit
	case k == "enter" && time.Since(a.began) >= introSkip:
		a.began = time.Time{}
	}
	return nil
}
