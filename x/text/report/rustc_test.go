package report

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// markerHighlighter wraps every line in SGR reverse video and records the
// language it was asked for.
type markerHighlighter struct {
	language string
}

func (h *markerHighlighter) Lines(src, language string) []string {
	h.language = language
	lines := strings.Split(src, "\n")
	for i := range lines {
		lines[i] = "\x1b[7m" + lines[i] + "\x1b[0m"
	}
	return lines
}

func TestWriteRustcSnippetUnderline(t *testing.T) {
	t.Parallel()
	src := []byte("package main\n\nfunc Hello() {}\n")
	f := Finding{
		RuleID:  "demo/hello",
		Level:   LevelError,
		Message: "don't greet",
		File:    "main.go",
		Line:    3,
		Column:  6,
		EndLine: 3,
		EndCol:  11,
		Snippet: "Hello",
		Source:  src,
	}
	var buf bytes.Buffer
	require.NoError(t, newRustcWriter(&buf, "", false).write([]Finding{f}))
	want := "" +
		"error[demo/hello]: don't greet\n" +
		" --> main.go:3:6\n" +
		"2 | \n" +
		"3 | func \x1b[4mHello\x1b[24m() {}\n"
	require.Equal(t, want, buf.String())
}

func TestWriteRustcExclusiveNewlineEnd(t *testing.T) {
	t.Parallel()
	src := []byte("import unused \"fmt\"\n\nfunc main() {}\n")
	f := Finding{
		RuleID:  "imports/unused-named",
		Level:   LevelWarning,
		Message: "unused named import",
		File:    "main.go",
		Line:    1,
		Column:  1,
		EndLine: 2,
		EndCol:  1,
		Source:  src,
	}
	var buf bytes.Buffer
	require.NoError(t, WriteRustc(&buf, "", []Finding{f}))
	got := buf.String()
	require.Contains(t, got, "1 | \x1b[4mimport unused \"fmt\"\x1b[24m")
	require.NotContains(t, got, "2 | \x1b[4m")
	require.NotContains(t, got, "3 |")
}

func TestWriteRustcSnippetFallback(t *testing.T) {
	t.Parallel()
	f := Finding{
		RuleID:  "x",
		Level:   LevelWarning,
		Message: "here",
		File:    "a.go",
		Line:    12,
		Column:  1,
		EndLine: 12,
		EndCol:  4,
		Snippet: "foo",
	}
	var buf bytes.Buffer
	require.NoError(t, WriteRustc(&buf, "", []Finding{f}))
	got := buf.String()
	require.Contains(t, got, "warning[x]: here")
	require.Contains(t, got, "12 | \x1b[4mfoo\x1b[24m")
}

func TestWriteRustcHighlightsByDefault(t *testing.T) {
	t.Parallel()
	src := []byte("package main\n\nfunc main() {}\n")
	f := Finding{
		Level:   LevelNote,
		Message: "here",
		File:    "main.go",
		Line:    3,
		Column:  6,
		EndLine: 3,
		EndCol:  10,
		Source:  src,
	}
	var buf bytes.Buffer
	require.NoError(t, newRustcWriter(&buf, "", true).write([]Finding{f}))
	// The LEWTEC Dark keyword color is #8ecbff.
	require.Contains(t, buf.String(), "\x1b[38;2;142;203;255mfunc\x1b[0m")
}

func TestWriteRustcOptionsUsesHighlighter(t *testing.T) {
	t.Parallel()
	src := []byte("package main\n")
	f := Finding{Level: LevelNote, Message: "here", File: "main.go", Line: 1, Column: 1, EndLine: 1, EndCol: 13, Source: src}
	highlighter := &markerHighlighter{}
	var buf bytes.Buffer
	rw := newRustcWriter(&buf, "", true)
	rw.highlighter = highlighter
	rw.language = "go"
	require.NoError(t, rw.write([]Finding{f}))
	require.Equal(t, "go", highlighter.language)
	require.Contains(t, buf.String(), "\x1b[7m")
	require.Contains(t, buf.String(), "package main")
}

func TestWriteRustcOptionsNoColorStaysPlain(t *testing.T) {
	t.Parallel()
	src := []byte("package main\n")
	f := Finding{Level: LevelNote, Message: "here", File: "main.go", Line: 1, Column: 1, EndLine: 1, EndCol: 13, Source: src}
	var buf bytes.Buffer
	require.NoError(t, WriteRustcOptions(&buf, "", []Finding{f}, RustcOptions{Highlighter: &markerHighlighter{}}))
	require.NotContains(t, buf.String(), "\x1b[7m")
}

func TestWriteRustcFixDiff(t *testing.T) {
	t.Parallel()
	src := []byte("func Hello() {}\n")
	f := Finding{
		Level:   LevelNote,
		Message: "rename",
		File:    "a.go",
		Line:    1,
		Column:  6,
		EndLine: 1,
		EndCol:  11,
		Fixable: true,
		Source:  src,
		Edits: []Edit{{
			File:      "a.go",
			StartByte: 5,
			EndByte:   10,
			NewText:   "Bye",
		}},
	}
	var buf bytes.Buffer
	require.NoError(t, newRustcWriter(&buf, "", false).write([]Finding{f}))
	got := buf.String()
	require.Contains(t, got, "help: fix available")
	require.Contains(t, got, "- func Hello() {}")
	require.Contains(t, got, "+ func Bye() {}")
}
