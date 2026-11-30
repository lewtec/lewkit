package highlight

import (
	"bytes"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

const goSource = "package main\n\nfunc main() {\n\tprintln(42)\n}\n"

var errWrite = errors.New("write failed")

type errorWriter struct{}

func (errorWriter) Write([]byte) (int, error) {
	return 0, errWrite
}

func TestNewDefaultsToDark(t *testing.T) {
	t.Parallel()
	renderer := New(nil)
	require.Same(t, &Dark, renderer.palette)
}

func TestZeroRenderer(t *testing.T) {
	t.Parallel()
	var renderer Renderer
	require.Same(t, &Dark, renderer.colors())
	require.Contains(t, renderer.ANSI(goSource, "go"), "\x1b[38;2;")
}

func TestDetect(t *testing.T) {
	t.Parallel()
	require.Equal(t, "go", Detect(goSource))
}

func TestLanguages(t *testing.T) {
	t.Parallel()
	languages := Languages()
	require.Contains(t, languages, "go")
	require.Contains(t, languages, "py")
}

func TestANSI(t *testing.T) {
	t.Parallel()
	renderer := New(&Light)
	got := renderer.ANSI(goSource, "go")
	require.Contains(t, got, "\x1b[38;2;")
	require.Contains(t, got, "package")
}

func TestANSIUnknownLanguageIsPlain(t *testing.T) {
	t.Parallel()
	renderer := New(&Light)
	require.Equal(t, goSource, renderer.ANSI(goSource, "not-a-language"))
}

func TestANSIEmptyLanguageDetects(t *testing.T) {
	t.Parallel()
	renderer := New(&Light)
	got := renderer.ANSI(goSource, "")
	require.Contains(t, got, "\x1b[38;2;")
	require.NotEqual(t, renderer.ANSI(goSource, "not-a-language"), got)
}

func TestLines(t *testing.T) {
	t.Parallel()
	src := "package main\n\n/* a\nb */\nfunc main() {}\n"
	lines := New(nil).Lines(src, "go")
	require.Len(t, lines, 6)
	require.Contains(t, lines[0], "\x1b[38;2;")
	require.Contains(t, lines[0], "package")
	require.Empty(t, lines[5])
	// A token that spans lines closes on each line.
	for _, line := range []string{lines[2], lines[3]} {
		require.Contains(t, line, "\x1b[38;2;")
		require.Contains(t, line, "\x1b[0m")
	}
}

func TestLinesEmpty(t *testing.T) {
	t.Parallel()
	require.Nil(t, New(nil).Lines("", "go"))
}

func TestLinesUnknownLanguageIsPlain(t *testing.T) {
	t.Parallel()
	lines := New(nil).Lines("package main\n", "not-a-language")
	require.Equal(t, []string{"package main", ""}, lines)
}

func TestWriteANSI(t *testing.T) {
	t.Parallel()
	renderer := New(&Dark)
	var buffer bytes.Buffer
	require.NoError(t, renderer.WriteANSI(&buffer, goSource, "go"))
	require.Equal(t, renderer.ANSI(goSource, "go"), buffer.String())
}

func TestHTMLPlainEscapes(t *testing.T) {
	t.Parallel()
	renderer := New(&Light)
	got := renderer.HTML("<tag>", "not-a-language", HTMLOptions{Inline: true})
	require.Contains(t, got, "&lt;tag&gt;")
	require.Contains(t, got, `data-lang="not-a-language"`)
}

func TestHTMLClasses(t *testing.T) {
	t.Parallel()
	renderer := New(&Dark)
	got := renderer.HTML(goSource, "go", HTMLOptions{Classes: true, ClassPrefix: "lew"})
	require.Contains(t, got, `class="lew lew-lang-go lew-multiline"`)
	require.Contains(t, got, `class="lew-kwd"`)
	require.NotContains(t, got, "style=")
}

func TestHTMLHideLineNumbers(t *testing.T) {
	t.Parallel()
	renderer := New(&Dark)
	require.Contains(t, renderer.HTML(goSource, "go", HTMLOptions{}), "limn-numbers")
	require.NotContains(t, renderer.HTML(goSource, "go", HTMLOptions{HideLineNumbers: true}), "limn-numbers")
}

func TestWriteHTML(t *testing.T) {
	t.Parallel()
	renderer := New(&Dark)
	var buffer bytes.Buffer
	require.NoError(t, renderer.WriteHTML(&buffer, goSource, "go", HTMLOptions{}))
	require.Equal(t, renderer.HTML(goSource, "go", HTMLOptions{}), buffer.String())
}

func TestCSS(t *testing.T) {
	t.Parallel()
	got := New(&Light).CSS("lew")
	require.Contains(t, got, ".lew {")
	require.Contains(t, got, ".lew-kwd { color: #0b5a9e; }")
}

func TestCSSVars(t *testing.T) {
	t.Parallel()
	got := New(&Light).CSSVars("lew")
	require.Contains(t, got, "--lew-bg: #ffffff;")
	require.Contains(t, got, "--lew-kwd: #0b5a9e;")
}

func TestWriteError(t *testing.T) {
	t.Parallel()
	renderer := New(nil)
	require.ErrorIs(t, renderer.WriteANSI(errorWriter{}, goSource, "go"), errWrite)
	require.ErrorIs(t, renderer.WriteHTML(errorWriter{}, goSource, "go", HTMLOptions{}), errWrite)
}
