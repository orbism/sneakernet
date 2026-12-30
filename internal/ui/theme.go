package ui

import "github.com/charmbracelet/lipgloss"

// theme is the only place colours live, so later versions can add more.
type theme struct{ text, dim, bright, pick, pickBright lipgloss.Style }

func newTheme(text, dim, bright, back lipgloss.Color) theme {
	on := func(c lipgloss.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c).Background(back) }
	return theme{
		text: on(text), dim: on(dim), bright: on(bright).Bold(true),
		pick:       lipgloss.NewStyle().Foreground(back).Background(text),
		pickBright: lipgloss.NewStyle().Foreground(back).Background(bright).Bold(true),
	}
}

var amber = newTheme("#ffb52e", "#c98a1c", "#ffe0a0", "#140c02")
