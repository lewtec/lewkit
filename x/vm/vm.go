// Package vm runs virtual machines: a backend-agnostic Config and Machine,
// and a registry of the backends that provide them. A program that uses a
// backend imports it for its registration side effect:
//
//	import _ "github.com/lewtec/lewkit/x/vm/roomette"
//
// Only the imported backends, and so only their kernels and dependencies,
// are in the program.
package vm

import (
	"context"
	"fmt"
	"io"
	"sync"

	"github.com/lewtec/lewkit/x/errs"
)

// Errors shared by the package.
var (
	// ErrBackend means no backend is registered by that name.
	ErrBackend = errs.Wrap(errs.ErrNotFound, "vm backend")
	// ErrGuestHalted means the guest ended without powering off.
	ErrGuestHalted = errs.Wrap(errs.ErrUnavailable, "guest halted")
)

// Config is one machine to boot.
type Config struct {
	// Kernel is the guest kernel, nil for the backend's own.
	Kernel []byte
	// InitFiles are executable files for the guest initramfs, by path
	// in it. A file named init is the guest first program.
	InitFiles map[string][]byte
	// Disks are the guest block devices, in order.
	Disks []Disk
	// Console receives the guest console output.
	Console io.Writer
	// ConsoleInput is what the guest programs read from the console.
	ConsoleInput io.Reader
	// Shares are host directories that the guest mounts by tag.
	Shares []Share
	// Network is the guest's network, nil for none.
	Network *Network
	// Memory is the guest memory in bytes, 0 for the backend's default.
	Memory int64
	// CPUs is the guest CPU count, 0 for the backend's default.
	CPUs int
}

// Machine is one running guest.
type Machine interface {
	// Wait blocks until the guest ends or ctx is done.
	Wait(ctx context.Context) error
	// Stop ends the guest and waits for it.
	Stop(ctx context.Context) error
	// Stats reads how the guest's kernel uses its memory.
	Stats(ctx context.Context) (Stats, error)
}

// Backend is one machine implementation.
type Backend struct {
	// Name is the backend's name, such as "roomette".
	Name string
	// Start boots a machine.
	Start func(ctx context.Context, config Config) (Machine, error)
}

var (
	backendsMu sync.Mutex
	backends   = map[string]Backend{}
)

// Register adds a backend to the registry. A backend package calls it
// from init, and Start finds the backend from then on. A later
// registration of the same name replaces the earlier one.
func Register(backend Backend) {
	backendsMu.Lock()
	defer backendsMu.Unlock()
	backends[backend.Name] = backend
}

// Start boots a machine with the backend named name.
func Start(ctx context.Context, name string, config Config) (Machine, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	backendsMu.Lock()
	backend, ok := backends[name]
	backendsMu.Unlock()
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrBackend, name)
	}
	return backend.Start(ctx, config)
}
