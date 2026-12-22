package driver_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	_ "github.com/lewtec/lewkit/x/driver/exec/prelude"
	"github.com/lewtec/lewkit/x/test"
	"github.com/lewtec/lewkit/x/workflow/driver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMakeRunsGraph(t *testing.T) {
	if runtime.GOOS == "windows" {
		test.Skip(t, "fixture uses a POSIX shell")
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Makefile"), []byte(`
all: out
out:
	echo ok > out
`), 0o644))
	t.Setenv("PATH", shOnlyPath(t))

	require.NoError(t, driver.RunMake(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, []string{"all"}))
	data, err := os.ReadFile(filepath.Join(dir, "out"))
	require.NoError(t, err)
	assert.Equal(t, "ok\n", string(data))
}

func TestInteractiveMakeSetsChildEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		test.Skip(t, "fixture uses a POSIX shell")
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Makefile"), []byte(`
all:
	echo $$LEWKIT_INTERACTIVE-$$MODOT_INTERACTIVE > env.txt
`), 0o644))
	t.Setenv("PATH", shOnlyPath(t))

	ctx := driver.WithInteractive(t.Context())
	require.NoError(t, driver.RunMake(ctx, filepath.Join(dir, "Makefile"), dir, nil, []string{"all"}))
	data, err := os.ReadFile(filepath.Join(dir, "env.txt"))
	require.NoError(t, err)
	assert.Equal(t, "1-1\n", string(data))
}

func TestInteractiveDeferredRecipeReadsOrderOnlyOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		test.Skip(t, "fixture uses a POSIX shell")
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Makefile"), []byte(`
all: | flags
	echo $(file < flags) > out
flags:
	echo hi > flags
`), 0o644))
	t.Setenv("PATH", shOnlyPath(t))

	ctx := driver.WithInteractive(t.Context())
	require.NoError(t, driver.RunMake(ctx, filepath.Join(dir, "Makefile"), dir, nil, []string{"all"}))
	data, err := os.ReadFile(filepath.Join(dir, "out"))
	require.NoError(t, err)
	assert.Equal(t, "hi\n", string(data))
}

func TestDefaultToolResolverUsesLock(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "modot.lock.json"), []byte("{"), 0o644))
	driver.SetToolResolver(nil)

	_, err := driver.ResolveTool(t.Context(), dir, "mise", "mise")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "modot.lock.json")
}

func shOnlyPath(t *testing.T) string {
	t.Helper()
	sh, err := exec.LookPath("sh")
	require.NoError(t, err)
	bin := t.TempDir()
	require.NoError(t, os.Symlink(sh, filepath.Join(bin, "sh")))
	return bin
}
