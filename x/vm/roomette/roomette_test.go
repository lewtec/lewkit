//go:build amd64 || arm64

package roomette

import (
	"context"
	"testing"

	room "github.com/adrianliechti/roomette"
	"github.com/lewtec/lewkit/x/errs"
	"github.com/lewtec/lewkit/x/vm"
	"github.com/stretchr/testify/require"
)

func TestProtocolName(t *testing.T) {
	name, err := protocolName(vm.ProtocolTCP)
	require.NoError(t, err)
	require.Equal(t, "tcp", name)
	name, err = protocolName(vm.ProtocolUDP)
	require.NoError(t, err)
	require.Equal(t, "udp", name)
	_, err = protocolName(vm.Protocol("sctp"))
	require.ErrorIs(t, err, errs.ErrUnsupported)
}

func TestGuestError(t *testing.T) {
	require.NoError(t, guestError(nil))
	require.ErrorIs(t, guestError(&room.ExitError{Code: room.ExitHalt}), vm.ErrGuestHalted)
	restart := &room.ExitError{Code: room.ExitRestart}
	require.ErrorIs(t, guestError(restart), restart)
	require.ErrorIs(t, guestError(context.Canceled), context.Canceled)
}

func TestStatsWithoutGuest(t *testing.T) {
	m := &machine{}
	_, err := m.Stats(t.Context())
	require.ErrorIs(t, err, errs.ErrUnsupported)
}

func TestGuestConfig(t *testing.T) {
	m := &machine{}
	guest, err := m.guest(t.Context(), vm.Config{
		InitFiles: map[string][]byte{"init": []byte("#!/bin/sh\n")},
		Memory:    64 << 20,
		CPUs:      2,
	})
	require.NoError(t, err)
	require.NotNil(t, guest.Kernel)
	require.Equal(t, int64(64<<20), guest.Memory)
	require.Equal(t, 2, guest.CPUs)
	require.Equal(t, []byte("#!/bin/sh\n"), guest.InitFiles["init"])
	require.Nil(t, guest.Network)
	require.NotNil(t, m.monitor)
}

func TestGuestShareRequired(t *testing.T) {
	m := &machine{}
	_, err := m.guest(t.Context(), vm.Config{Shares: []vm.Share{{Tag: "root"}}})
	require.ErrorIs(t, err, errs.ErrRequired)
}

func TestDiskFormat(t *testing.T) {
	m := &machine{}
	_, err := m.disk(vm.Disk{Path: "/dev/null", Format: vm.DiskFormatQCOW2})
	require.ErrorIs(t, err, errs.ErrUnsupported)
	_, err = m.disk(vm.Disk{})
	require.ErrorIs(t, err, errs.ErrRequired)
}
