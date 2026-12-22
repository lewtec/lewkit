package highlight

import (
	"io"

	"github.com/ekesti/limn"
	"github.com/ekesti/limn/lang"
	"github.com/ekesti/limn/render"
	"github.com/ekesti/limn/theme"
)

// Renderer highlights source in one palette. The zero Renderer uses Dark and
// every built-in language.
type Renderer struct {
	palette *theme.Theme
	reg     *limn.Registry
}

// New returns a Renderer for palette. A nil palette uses Dark.
func New(palette *theme.Theme) *Renderer {
	if palette == nil {
		palette = &Dark
	}
	return &Renderer{palette: palette, reg: lang.All()}
}

func (r *Renderer) colors() *theme.Theme {
	if r.palette == nil {
		return &Dark
	}
	return r.palette
}

func (r *Renderer) registry() *limn.Registry {
	if r.reg == nil {
		return lang.All()
	}
	return r.reg
}

// Detect guesses the language of src. It returns "plain" for prose.
func Detect(src string) string {
	return limn.DetectIn(src, lang.All())
}

// Languages lists the canonical language names, sorted.
func Languages() []string {
	return lang.All().Names()
}

// language returns language, or the detected language when it is empty.
func (r *Renderer) language(src, language string) string {
	if language != "" {
		return language
	}
	return limn.DetectIn(src, r.registry())
}

// ANSI highlights src with 24-bit ANSI truecolor escape sequences.
// An empty language detects the language from src. An unknown language
// renders plain text.
func (r *Renderer) ANSI(src, language string) string {
	return render.ANSI(r.registry(), src, r.language(src, language), r.colors())
}

// WriteANSI writes 24-bit ANSI truecolor output to w. An empty language
// detects the language from src. An unknown language renders plain text.
func (r *Renderer) WriteANSI(w io.Writer, src, language string) error {
	return render.WriteANSI(w, r.registry(), src, r.language(src, language), r.colors())
}

// Lines highlights src and returns one self-contained string per line. A
// trailing newline yields a final empty line, like strings.Split. An empty
// source returns nil. Escapes close on the line that opens them, so a caller
// can put a gutter or another decoration before each line. An empty language
// detects the language from src. An unknown language renders plain text.
func (r *Renderer) Lines(src, language string) []string {
	if src == "" {
		return nil
	}
	registry := r.registry()
	tokens := limn.TokenizeAppend(nil, src, registry.Lookup(r.language(src, language)), registry)
	byLine := limn.SplitLines(src, tokens)
	lines := make([]string, len(byLine))
	for i, lineTokens := range byLine {
		lines[i] = render.ANSITokens(src, lineTokens, r.colors())
	}
	return lines
}

// HTMLOptions configures HTML rendering.
type HTMLOptions struct {
	// Classes renders class names instead of inline styles. Pair the output
	// with CSS on the same Renderer.
	Classes bool
	// ClassPrefix is the prefix for class names. The empty string uses
	// "limn".
	ClassPrefix string
	// Inline renders a code element instead of a block.
	Inline bool
	// HideLineNumbers omits the line-number gutter on multiline blocks.
	HideLineNumbers bool
}

func (o HTMLOptions) renderOptions(language string, palette *theme.Theme) render.HTMLOptions {
	return render.HTMLOptions{
		Lang:            language,
		Theme:           palette,
		Classes:         o.Classes,
		ClassPrefix:     o.ClassPrefix,
		Inline:          o.Inline,
		HideLineNumbers: o.HideLineNumbers,
	}
}

// HTML renders src as HTML. An empty language detects the language from src.
// An unknown language renders plain text.
func (r *Renderer) HTML(src, language string, options HTMLOptions) string {
	return render.HTML(r.registry(), src, options.renderOptions(r.language(src, language), r.colors()))
}

// WriteHTML writes HTML to w. An empty language detects the language from
// src. An unknown language renders plain text.
func (r *Renderer) WriteHTML(w io.Writer, src, language string, options HTMLOptions) error {
	return render.WriteHTML(w, r.registry(), src, options.renderOptions(r.language(src, language), r.colors()))
}

// CSS returns stylesheet rules for HTML rendered with Classes. An empty
// prefix uses "limn".
func (r *Renderer) CSS(prefix string) string {
	return render.CSS(r.colors(), prefix)
}

// CSSVars returns CSS custom property declarations for the palette. An empty
// prefix uses "limn".
func (r *Renderer) CSSVars(prefix string) string {
	return render.CSSVars(r.colors(), prefix)
}
