package vm

import (
	"context"
	"testing"

	"github.com/lewtec/lewkit/x/errs"
	"github.com/stretchr/testify/require"
)

// fakeMachine is a Machine with fixed results.
type fakeMachine struct {
	wait  error
	stats Stats
}

func (m fakeMachine) Wait(context.Context) error           { return m.wait }
func (m fakeMachine) Stop(context.Context) error           { return nil }
func (m fakeMachine) Stats(context.Context) (Stats, error) { return m.stats, nil }

func TestStart(t *testing.T) {
	name := "test-" + t.Name()
	Register(Backend{Name: name, Start: func(_ context.Context, config Config) (Machine, error) {
		return fakeMachine{stats: Stats{Total: uint64(config.Memory)}}, nil
	}})
	machine, err := Start(t.Context(), name, Config{Memory: 1 << 20})
	require.NoError(t, err)
	stats, err := machine.Stats(t.Context())
	require.NoError(t, err)
	require.Equal(t, uint64(1<<20), stats.Total)
}

func TestStartUnknown(t *testing.T) {
	_, err := Start(t.Context(), "missing-backend", Config{})
	require.ErrorIs(t, err, ErrBackend)
	require.ErrorIs(t, err, errs.ErrNotFound)
}

func TestStartCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := Start(ctx, "any", Config{})
	require.ErrorIs(t, err, context.Canceled)
}

func TestStatsUsed(t *testing.T) {
	require.Equal(t, uint64(30), Stats{Total: 100, Free: 70}.Used())
}

func TestParseProtocol(t *testing.T) {
	protocol, err := ParseProtocol("tcp")
	require.NoError(t, err)
	require.Equal(t, ProtocolTCP, protocol)
	require.Equal(t, []Protocol{ProtocolTCP, ProtocolUDP}, Protocol("").Values())
	require.True(t, ProtocolUDP.IsValid())
	_, err = ParseProtocol("sctp")
	require.ErrorIs(t, err, ErrProtocol)
	require.ErrorIs(t, err, errs.ErrUnknown)
}

func TestParseDiskFormat(t *testing.T) {
	format, err := ParseDiskFormat("raw")
	require.NoError(t, err)
	require.Equal(t, DiskFormatRaw, format)
	require.True(t, DiskFormatQCOW2.IsValid())
	require.False(t, DiskFormat("vmdk").IsValid())
}
