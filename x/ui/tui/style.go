package tui

import "charm.land/lipgloss/v2"

// styles are resolved once from the terminal background. Bubble Tea reports
// that background through [tea.BackgroundColorMsg], so nothing here queries
// the terminal while the package initializes.
type styles struct {
	active lipgloss.Style
	done   lipgloss.Style
	bar    lipgloss.Style
	input  lipgloss.Style
	hint   lipgloss.Style
	choice lipgloss.Style
	pick   lipgloss.Style
	back   lipgloss.Style
	next   lipgloss.Style
}

func newStyles(dark bool) styles {
	lightDark := lipgloss.LightDark(dark)
	accent := lightDark(lipgloss.Color("4"), lipgloss.Color("14"))
	green := lightDark(lipgloss.Color("2"), lipgloss.Color("10"))
	muted := lightDark(lipgloss.Color("8"), lipgloss.Color("8"))
	return styles{
		active: lipgloss.NewStyle().Foreground(accent).Bold(true),
		done:   lipgloss.NewStyle().Foreground(green),
		bar:    lipgloss.NewStyle().Foreground(muted),
		input:  lipgloss.NewStyle().Foreground(accent),
		hint:   lipgloss.NewStyle().Foreground(muted).Italic(true),
		choice: lipgloss.NewStyle().Foreground(muted),
		pick:   lipgloss.NewStyle().Foreground(accent).Bold(true),
		back:   lipgloss.NewStyle().Foreground(muted),
		next:   lipgloss.NewStyle().Foreground(accent).Bold(true),
	}
}
