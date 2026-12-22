package mise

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
	miseBin := fakeMise(t, dir)
	driver.SetToolResolver(func(context.Context, string, string, string) (string, error) { return miseBin, nil })
	t.Cleanup(func() { driver.SetToolResolver(nil) })
	p := &Provider{}

	for _, task := range []string{"build", "b"} {
		plan, err := p.Build(t.Context(), driver.Request{
			Root: dir,
			Step: driver.Step{Provider: "mise", Arg: task},
		})
		require.NoError(t, err)
		require.NoError(t, driver.RunPlan(t.Context(), plan))
	}
	data, err := os.ReadFile(filepath.Join(dir, "out.txt"))
	require.NoError(t, err)
	assert.Equal(t, "built\n", string(data))
}

func TestProviderErrors(t *testing.T) {
	if runtime.GOOS == "windows" {
		test.Skip(t, "fixture uses a POSIX shell script")
	}
	dir := t.TempDir()
	miseBin := fakeMise(t, dir)
	driver.SetToolResolver(func(context.Context, string, string, string) (string, error) { return miseBin, nil })
	t.Cleanup(func() { driver.SetToolResolver(nil) })
	p := &Provider{}

	_, err := p.Build(t.Context(), driver.Request{
		Root: dir,
		Step: driver.Step{Provider: "mise"},
	})
	require.ErrorIs(t, err, ErrTaskRequired)

	_, err = p.Build(t.Context(), driver.Request{
		Root: dir,
		Step: driver.Step{Provider: "mise", Arg: "missing"},
	})
	require.ErrorIs(t, err, ErrTaskNotFound)
	assert.Contains(t, err.Error(), `"missing"`)
	assert.Contains(t, err.Error(), "available: b, build")
}

func fakeMise(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "fake-mise")
	script := `#!/bin/sh
if [ "$1" = "tasks" ]; then
	printf '%s\n' '[{"name":"build","aliases":["b"]}]'
	exit 0
fi
if [ "$1" = "run" ]; then
	echo built > out.txt
	exit 0
fi
echo "unexpected arguments: $*" >&2
exit 2
`
	require.NoError(t, os.WriteFile(path, []byte(script), 0o755))
	return path
}
