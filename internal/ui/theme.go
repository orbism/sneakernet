package ui

import (
	"fmt"

	"github.com/charmbracelet/lipgloss"
)

// theme is the only place colours live, so later versions can add more.
type theme struct {
	text, dim, bright, pick, pickBright lipgloss.Style
	shades                              [16]lipgloss.Color // background to highlight, for the logo
}

func newTheme(text, dim, bright, back lipgloss.Color) theme {
	on := func(c lipgloss.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c).Background(back) }
	return theme{
		text: on(text), dim: on(dim), bright: on(bright).Bold(true),
		pick:       lipgloss.NewStyle().Foreground(back).Background(text),
		pickBright: lipgloss.NewStyle().Foreground(back).Background(bright).Bold(true),
		shades:     ramp(back, text, bright),
	}
}

// ramp runs from back through text and bright to nearly white.
func ramp(back, text, bright lipgloss.Color) (out [16]lipgloss.Color) {
	stops := []struct {
		at  int
		rgb [3]int
	}{{at: 0}, {at: 8}, {at: 13}, {at: 15}}
	for i, c := range []lipgloss.Color{back, text, bright} {
		fmt.Sscanf(string(c), "#%02x%02x%02x", &stops[i].rgb[0], &stops[i].rgb[1], &stops[i].rgb[2])
	}
	for i, v := range stops[2].rgb {
		stops[3].rgb[i] = v + (255-v)*2/3
	}
	n := 1
	for i := range out {
		if i > stops[n].at {
			n++
		}
		a, b := stops[n-1], stops[n]
		mix := func(k int) int { return a.rgb[k] + (b.rgb[k]-a.rgb[k])*(i-a.at)/(b.at-a.at) }
		out[i] = lipgloss.Color(fmt.Sprintf("#%02x%02x%02x", mix(0), mix(1), mix(2)))
	}
	return out
}

var amber = newTheme("#ffb52e", "#c98a1c", "#ffe0a0", "#140c02")
