package x

import (
	"testing"

	"github.com/lewtec/lewkit/x/workflow/driver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestShellArgs(t *testing.T) {
	t.Parallel()

	assert.Equal(t, []string{"-c", "ls -lha"}, shellArgs("sh", "ls -lha"))
	assert.Equal(t, []string{"-c", "ls -lha"}, shellArgs("/usr/bin/bash", "ls -lha"))
	assert.Equal(t, []string{"-c", "ls -lha"}, shellArgs("fish", "ls -lha"))
	assert.Equal(t, []string{"-Command", "Get-ChildItem"}, shellArgs("pwsh", "Get-ChildItem"))
	assert.Equal(t, []string{"-Command", "Get-ChildItem"}, shellArgs("/usr/bin/powershell.exe", "Get-ChildItem"))
	assert.Equal(t, []string{"/c", "dir"}, shellArgs("cmd.exe", "dir"))
}

func TestProviderRequiresCommand(t *testing.T) {
	t.Parallel()

	_, err := (Provider{}).Build(t.Context(), driver.Request{Step: driver.Step{Provider: "x"}})
	require.ErrorIs(t, err, ErrCommandRequired)
}
