package taskfile

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/lewtec/lewkit/x/test"
	"github.com/lewtec/lewkit/x/workflow/driver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProviderRunsTaskAndAlias(t *testing.T) {
	if runtime.GOOS == "windows" {
		test.Skip(t, "fixture uses a POSIX shell script")
	}
	dir := t.TempDir()
	taskBin := fakeTask(t, dir)
	driver.SetToolResolver(func(context.Context, string, string, string) (string, error) { return taskBin, nil })
	t.Cleanup(func() { driver.SetToolResolver(nil) })
	p := newProvider("taskfile", &taskCache{})

	plan, err := p.Build(t.Context(), driver.Request{
		Root: dir,
		Step: driver.Step{Provider: "taskfile", Arg: "build"},
	})
	require.NoError(t, err)
	require.NoError(t, driver.RunPlan(t.Context(), plan))
	data, err := os.ReadFile(filepath.Join(dir, "out.txt"))
	require.NoError(t, err)
	assert.Equal(t, "built\n", string(data))

	for _, step := range []driver.Step{
		{Provider: "task", Arg: "b"},
		{Provider: "taskfile"},
	} {
		plan, err = p.Build(t.Context(), driver.Request{Root: dir, Step: step})
		require.NoError(t, err)
		require.NoError(t, driver.RunPlan(t.Context(), plan))
	}
	data, err = os.ReadFile(filepath.Join(dir, "default.txt"))
	require.NoError(t, err)
	assert.Equal(t, "default\n", string(data))
}

func TestProviderReportsUnknownTask(t *testing.T) {
	if runtime.GOOS == "windows" {
		test.Skip(t, "fixture uses a POSIX shell script")
	}
	dir := t.TempDir()
	taskBin := fakeTask(t, dir)
	driver.SetToolResolver(func(context.Context, string, string, string) (string, error) { return taskBin, nil })
	t.Cleanup(func() { driver.SetToolResolver(nil) })
	p := newProvider("taskfile", &taskCache{})

	_, err := p.Build(t.Context(), driver.Request{
		Root: dir,
		Step: driver.Step{Provider: "taskfile", Arg: "missing"},
	})
	require.ErrorIs(t, err, ErrTaskNotFound)
	assert.Contains(t, err.Error(), `"missing"`)
	assert.Contains(t, err.Error(), "available: b, build, default")
}

func fakeTask(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "fake-task")
	script := `#!/bin/sh
if [ "$1" = "--list-all" ]; then
	printf '%s\n' '{"tasks":[{"name":"build","aliases":["b"]},{"name":"default","aliases":[]}]}'
	exit 0
fi
case "$1" in
build|b)
	echo built > out.txt
	;;
"")
	echo default > default.txt
	;;
*)
	echo "unknown task: $1" >&2
	exit 200
	;;
esac
`
	require.NoError(t, os.WriteFile(path, []byte(script), 0o755))
	return path
}
