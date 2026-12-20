package tui

import (
	"charm.land/lipgloss/v2"
	"charm.land/lipgloss/v2/compat"
)

var (
	accent = compat.AdaptiveColor{Light: lipgloss.Color("4"), Dark: lipgloss.Color("14")}
	green  = compat.AdaptiveColor{Light: lipgloss.Color("2"), Dark: lipgloss.Color("10")}
	muted  = compat.AdaptiveColor{Light: lipgloss.Color("8"), Dark: lipgloss.Color("8")}

	styleActive = lipgloss.NewStyle().Foreground(accent).Bold(true)
	styleDone   = lipgloss.NewStyle().Foreground(green)
	styleBar    = lipgloss.NewStyle().Foreground(muted)
	styleInput  = lipgloss.NewStyle().Foreground(accent)
	styleHint   = lipgloss.NewStyle().Foreground(muted).Italic(true)
	styleChoice = lipgloss.NewStyle().Foreground(muted)
	stylePick   = lipgloss.NewStyle().Foreground(accent).Bold(true)
	styleBack   = lipgloss.NewStyle().Foreground(muted)
	styleNext   = lipgloss.NewStyle().Foreground(accent).Bold(true)
)
