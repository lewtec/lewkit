package ninja_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/lewtec/lewkit/x/test"
	"github.com/lewtec/lewkit/x/workflow/driver"
	ninjaprovider "github.com/lewtec/lewkit/x/workflow/driver/ninja"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProviderRunsNinjaFileWithoutNinjaBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		test.Skip(t, "fixture uses a POSIX shell")
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "build.ninja"), []byte(`
rule gen
  command = echo hello > $out
build out.txt: gen
default out.txt
`), 0o644))
	t.Setenv("PATH", shOnlyPath(t))

	plan, err := ninjaprovider.Provider{}.Build(t.Context(), driver.Request{
		Root: dir,
		Step: driver.Step{Provider: "ninja", Arg: "out.txt"},
	})
	require.NoError(t, err)
	require.NoError(t, driver.RunPlan(t.Context(), plan))
	data, err := os.ReadFile(filepath.Join(dir, "out.txt"))
	require.NoError(t, err)
	assert.Equal(t, "hello\n", string(data))
}

func shOnlyPath(t *testing.T) string {
	t.Helper()
	sh, err := exec.LookPath("sh")
	require.NoError(t, err)
	bin := t.TempDir()
	require.NoError(t, os.Symlink(sh, filepath.Join(bin, "sh")))
	return bin
}
