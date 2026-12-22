//go:build amd64 || arm64

// Package roomette runs lewkit machines on Roomette, a pure-Go VMM whose
// guest is Linux built for WebAssembly.
package roomette

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	room "github.com/adrianliechti/roomette"
	"github.com/adrianliechti/roomette/virtiofs"
	"github.com/lewtec/lewkit/x/errs"
	"github.com/lewtec/lewkit/x/vm"
)

func init() {
	vm.Register(vm.Backend{Name: "roomette", Start: start})
}

// machine is one running Roomette guest.
type machine struct {
	cancel  context.CancelFunc
	done    chan struct{}
	err     error
	network *room.Network
	monitor *room.Monitor
	shares  []*virtiofs.Dir
	files   []*os.File
}

// start boots config on Roomette and returns the running machine.
func start(ctx context.Context, config vm.Config) (vm.Machine, error) {
	m := &machine{}
	guest, err := m.guest(ctx, config)
	if err != nil {
		m.close()
		return nil, err
	}
	runCtx, cancel := context.WithCancel(ctx)
	m.cancel = cancel
	m.done = make(chan struct{})
	go func() {
		m.err = room.Run(runCtx, guest)
		m.close()
		close(m.done)
	}()
	return m, nil
}

// guest builds the Roomette config and takes the host resources it names.
func (m *machine) guest(ctx context.Context, config vm.Config) (room.Config, error) {
	console := config.Console
	if console == nil {
		console = io.Discard
	}
	guest := room.Config{
		Kernel:       config.Kernel,
		InitFiles:    config.InitFiles,
		Console:      console,
		ConsoleInput: config.ConsoleInput,
		Memory:       config.Memory,
		CPUs:         config.CPUs,
	}
	if guest.Kernel == nil {
		guest.Kernel = room.Bundle
	}
	if config.Network != nil {
		network, err := room.NewNetworkWithPolicy(ctx, room.NetworkDefault)
		if err != nil {
			return room.Config{}, fmt.Errorf("%w: network: %w", errs.ErrUnavailable, err)
		}
		m.network = network
		for _, port := range config.Network.Publish {
			protocol, err := protocolName(port.Protocol)
			if err != nil {
				return room.Config{}, err
			}
			if err := network.Publish(protocol, port.HostAddress, port.GuestPort); err != nil {
				return room.Config{}, fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
			}
		}
		guest.Network = network
	}
	for _, share := range config.Shares {
		if share.Tag == "" || share.Path == "" {
			return room.Config{}, fmt.Errorf("%w: share tag and path", errs.ErrRequired)
		}
		if share.ReadOnly {
			guest.Shares = append(guest.Shares, room.Share{Tag: share.Tag, FS: virtiofs.FromFS(os.DirFS(share.Path))})
			continue
		}
		dir, err := virtiofs.NewDir(share.Path)
		if err != nil {
			return room.Config{}, fmt.Errorf("%w: share %s: %w", errs.ErrUnavailable, share.Tag, err)
		}
		m.shares = append(m.shares, dir)
		guest.Shares = append(guest.Shares, room.Share{Tag: share.Tag, FS: dir})
	}
	for _, disk := range config.Disks {
		converted, err := m.disk(disk)
		if err != nil {
			return room.Config{}, err
		}
		guest.Disks = append(guest.Disks, converted)
	}
	m.monitor = &room.Monitor{}
	guest.Monitor = m.monitor
	return guest, nil
}

// disk opens one host disk for the guest.
func (m *machine) disk(disk vm.Disk) (room.Disk, error) {
	if disk.Format != "" && disk.Format != vm.DiskFormatRaw {
		return room.Disk{}, fmt.Errorf("%w: disk format %s", errs.ErrUnsupported, disk.Format)
	}
	if disk.Path == "" {
		return room.Disk{}, fmt.Errorf("%w: disk path", errs.ErrRequired)
	}
	flags := os.O_RDONLY
	if !disk.ReadOnly {
		flags = os.O_RDWR
	}
	file, err := os.OpenFile(disk.Path, flags, 0)
	if err != nil {
		return room.Disk{}, fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
	}
	size := disk.Size
	if size == 0 {
		info, err := file.Stat()
		if err != nil {
			file.Close()
			return room.Disk{}, fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
		}
		size = info.Size()
	}
	m.files = append(m.files, file)
	return room.Disk{File: file, Size: size, ReadOnly: disk.ReadOnly}, nil
}

// close releases the host resources that the guest took.
func (m *machine) close() {
	if m.network != nil {
		m.network.Close()
		m.network = nil
	}
	for _, share := range m.shares {
		_ = share.Close()
	}
	m.shares = nil
	for _, file := range m.files {
		_ = file.Close()
	}
	m.files = nil
}

// Wait blocks until the guest ends or ctx is done.
func (m *machine) Wait(ctx context.Context) error {
	select {
	case <-m.done:
		return guestError(m.err)
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Stop ends the guest and waits for it.
func (m *machine) Stop(ctx context.Context) error {
	m.cancel()
	select {
	case <-m.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Stats reads how the guest's kernel uses its memory.
func (m *machine) Stats(ctx context.Context) (vm.Stats, error) {
	if m.monitor == nil {
		return vm.Stats{}, fmt.Errorf("%w: memory statistics", errs.ErrUnsupported)
	}
	stats, err := m.monitor.MemoryStats(ctx)
	if err != nil {
		return vm.Stats{}, fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
	}
	return vm.Stats{
		Total:       stats.Total,
		Free:        stats.Free,
		Available:   stats.Available,
		Caches:      stats.Caches,
		Faults:      stats.Faults,
		MajorFaults: stats.MajorFaults,
		OOMKills:    stats.OOMKills,
		AllocStalls: stats.AllocStalls,
		SwapIn:      stats.SwapIn,
		SwapOut:     stats.SwapOut,
	}, nil
}

// guestError maps Roomette's end of a guest to the vm errors.
func guestError(err error) error {
	if err == nil {
		return nil
	}
	var exit *room.ExitError
	if errors.As(err, &exit) && exit.Code == room.ExitHalt {
		return fmt.Errorf("%w: %w", vm.ErrGuestHalted, err)
	}
	return err
}

// protocolName is the transport name that Roomette publishes.
func protocolName(protocol vm.Protocol) (string, error) {
	switch protocol {
	case vm.ProtocolTCP:
		return "tcp", nil
	case vm.ProtocolUDP:
		return "udp", nil
	default:
		return "", fmt.Errorf("%w: protocol %q", errs.ErrUnsupported, protocol)
	}
}
