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
	_ "github.com/lewtec/lewkit/x/workflow/driver/prelude"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestXProviderRunsShellArgvAndOverride(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		test.Skip(t, "fixture uses a POSIX shell")
	}

	dir := t.TempDir()
	runner := driver.NewRunner(dir)
	require.NoError(t, runner.Run(t.Context(), "x:echo one >> order.txt"))
	require.NoError(t, runner.RunArgv(t.Context(), []string{"sh", "-c", "echo two >> order.txt"}))

	shPath, err := exec.LookPath("sh")
	require.NoError(t, err)
	require.NoError(t, runner.Run(t.Context(), "x.sh:echo three >> order.txt"))
	require.NoError(t, runner.Run(t.Context(), "x."+shPath+":echo four >> order.txt"))

	data, err := os.ReadFile(filepath.Join(dir, "order.txt"))
	require.NoError(t, err)
	assert.Equal(t, "one\ntwo\nthree\nfour\n", string(data))
}
