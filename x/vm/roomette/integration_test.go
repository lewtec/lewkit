//go:build amd64 || arm64

package roomette

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"

	"github.com/lewtec/lewkit/x/test"
	"github.com/lewtec/lewkit/x/vm"
	"github.com/stretchr/testify/require"
)

// TestIntegrationBoot boots a guest that prints a line and powers off.
// It is slow, so it runs only with LEWKIT_VM_INTEGRATION=1.
func TestIntegrationBoot(t *testing.T) {
	if os.Getenv("LEWKIT_VM_INTEGRATION") == "" {
		test.Skip(t, "set LEWKIT_VM_INTEGRATION=1")
	}
	const script = "#!/bin/busybox sh\necho lewkit-vm-ok\n/bin/busybox poweroff -f\n"
	var console bytes.Buffer
	machine, err := vm.Start(t.Context(), "roomette", vm.Config{
		CPUs:    1,
		Memory:  256 << 20,
		Console: &console,
		InitFiles: map[string][]byte{
			"init": []byte(script),
		},
	})
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	require.NoError(t, machine.Wait(ctx))
	require.Contains(t, console.String(), "lewkit-vm-ok")
}
