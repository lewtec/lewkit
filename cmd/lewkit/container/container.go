// Package container is the lewkit container command: a Docker-compatible
// CLI that runs each container in a virtual machine.
//
// Images are OCI images pulled from a registry and unpacked into a host
// directory. The guest mounts that directory over virtiofs, so a
// container needs no disk image and starts from what the image already
// holds.
package container

import (
	"github.com/lewtec/lewkit/x/errs"

	_ "github.com/lewtec/lewkit/x/driver/dirs/prelude"
	_ "github.com/lewtec/lewkit/x/vm/roomette"
)

// Errors shared by the command.
var (
	// ErrContainerNotFound means no container has the id or name.
	ErrContainerNotFound = errs.Wrap(errs.ErrNotFound, "container")
	// ErrContainerExists means the name is taken.
	ErrContainerExists = errs.Wrap(errs.ErrAlreadyExists, "container")
	// ErrContainerRunning means the container is still running.
	ErrContainerRunning = errs.Wrap(errs.ErrAlreadyExists, "container running")
	// ErrImageNotFound means the image is not in the local store.
	ErrImageNotFound = errs.Wrap(errs.ErrNotFound, "image")
	// ErrImageRequired means the command has no image.
	ErrImageRequired = errs.Wrap(errs.ErrMissing, "image")
	// ErrNoCommand means the image and the command line name no program.
	ErrNoCommand = errs.Wrap(errs.ErrMissing, "command")
	// ErrInvalidReference means the image reference does not parse.
	ErrInvalidReference = errs.Wrap(errs.ErrInvalid, "image reference")
	// ErrInvalidVolume means a -v value is not host:guest.
	ErrInvalidVolume = errs.Wrap(errs.ErrInvalid, "volume")
	// ErrInvalidPort means a -p value is not host:guest.
	ErrInvalidPort = errs.Wrap(errs.ErrInvalid, "port")
	// ErrInvalidEnv means a -e value is not NAME=VALUE.
	ErrInvalidEnv = errs.Wrap(errs.ErrInvalid, "environment")
	// ErrDaemon means the container daemon did not answer.
	ErrDaemon = errs.Wrap(errs.ErrUnavailable, "container daemon")
	// ErrExit means the command in the container failed.
	ErrExit = errs.Wrap(errs.ErrUnavailable, "container command")
)

// Cmd is lewkit container.
type Cmd struct {
	Run    *runCmd
	Ps     *psCmd
	Exec   *execCmd
	Logs   *logsCmd
	Stop   *stopCmd
	Rm     *rmCmd
	Images *imagesCmd
	Pull   *pullCmd
	Daemon *daemonCmd
}

// Description is the command summary.
func (Cmd) Description() string {
	return "run containers in virtual machines"
}
