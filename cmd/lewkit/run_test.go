package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/lewtec/lewkit/x/cmd"
	"github.com/lewtec/lewkit/x/entry"
	"github.com/lewtec/lewkit/x/release"
	"github.com/lewtec/lewkit/x/test"
	"github.com/lewtec/lewkit/x/workflow/driver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunUsage(t *testing.T) {
	text, err := cmd.Usage[workflowRunCmd](release.Name() + " run")
	require.NoError(t, err)
	assert.Contains(t, text, "provider workflow steps")
	assert.Contains(t, text, "make:target")
	assert.Contains(t, text, "mise:task")
}

func TestRunDefersTerminalOnlyWithInteractiveFlag(t *testing.T) {
	if runtime.GOOS == "windows" {
		test.Skip(t, "fixture uses a POSIX shell")
	}
	dir := t.TempDir()

	app := cmd.ParseOK[cmd.App[root]](t, "run", "-C", dir, "x:echo plain > plain.txt")
	require.NoError(t, entry.Run(t.Context(), func(ctx context.Context) error {
		require.NoError(t, app.Args.run.Run(ctx))
		data, err := os.ReadFile(filepath.Join(dir, "plain.txt"))
		require.NoError(t, err)
		assert.Equal(t, "plain\n", string(data))
		return nil
	}))

	app = cmd.ParseOK[cmd.App[root]](t, "run", "--interactive", "-C", dir, "x:echo interactive > interactive.txt")
	require.NoError(t, entry.Run(t.Context(), func(ctx context.Context) error {
		require.NoError(t, app.Args.run.Run(ctx))
		_, err := os.Stat(filepath.Join(dir, "interactive.txt"))
		require.ErrorIs(t, err, os.ErrNotExist)
		return nil
	}))
	data, err := os.ReadFile(filepath.Join(dir, "interactive.txt"))
	require.NoError(t, err)
	assert.Equal(t, "interactive\n", string(data))
}

func TestRunRequiresSteps(t *testing.T) {
	app := cmd.ParseOK[cmd.App[root]](t, "run")
	require.NotNil(t, app.Args.run)
	require.ErrorIs(t, app.Args.run.Run(t.Context()), cmd.ErrUsage)
}

func TestRunProviders(t *testing.T) {
	if runtime.GOOS == "windows" {
		test.Skip(t, "fixture uses a POSIX shell")
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Makefile"), []byte("all:\n\techo from-make > make.txt\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "build.ninja"), []byte(`
rule gen
  command = echo from-ninja > $out
build ninja.txt: gen
default ninja.txt
`), 0o644))

	for _, step := range []string{"make:all", "ninja:ninja.txt", "x:echo from-x > x.txt"} {
		app := cmd.ParseOK[cmd.App[root]](t, "run", "-C", dir, step)
		require.NoError(t, app.Run(t.Context()), step)
	}
	for name, want := range map[string]string{
		"make.txt":  "from-make\n",
		"ninja.txt": "from-ninja\n",
		"x.txt":     "from-x\n",
	} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		require.NoError(t, err)
		assert.Equal(t, want, string(data), name)
	}
}

func TestRunMiseProvider(t *testing.T) {
	if runtime.GOOS == "windows" {
		test.Skip(t, "fixture uses a POSIX shell script")
	}
	dir := t.TempDir()
	fake := filepath.Join(dir, "fake-mise")
	script := `#!/bin/sh
case "$1" in
tasks)
	printf '%s\n' '[{"name":"build","aliases":[]}]'
	;;
run)
	echo built > build.txt
	;;
*)
	echo "unexpected: $*" >&2
	exit 2
	;;
esac
`
	require.NoError(t, os.WriteFile(fake, []byte(script), 0o755))
	driver.SetToolResolver(func(context.Context, string, string, string) (string, error) { return fake, nil })
	t.Cleanup(func() { driver.SetToolResolver(nil) })

	app := cmd.ParseOK[cmd.App[root]](t, "run", "-C", dir, "mise:build")
	require.NoError(t, app.Run(t.Context()))
	data, err := os.ReadFile(filepath.Join(dir, "build.txt"))
	require.NoError(t, err)
	assert.Equal(t, "built\n", string(data))
}
