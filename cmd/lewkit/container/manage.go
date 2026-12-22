package container

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/lewtec/lewkit/x/cmd"
	"github.com/lewtec/lewkit/x/errs"
)

// psCmd is lewkit container ps.
type psCmd struct {
	All cmd.Flag `short:"a" long:"all" help:"show stopped containers too"`
}

// Description is the command summary.
func (psCmd) Description() string {
	return "list containers"
}

// Run prints the containers, running ones by default.
func (c *psCmd) Run(ctx context.Context) error {
	store, err := OpenStore(ctx)
	if err != nil {
		return err
	}
	containers, err := store.Containers()
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)
	if _, err := fmt.Fprintln(w, "CONTAINER ID\tIMAGE\tCOMMAND\tCREATED\tSTATUS\tPORTS\tNAMES"); err != nil {
		return err
	}
	for _, container := range containers {
		running := store.Running(container)
		if !running && !c.All.Value() {
			continue
		}
		status := "Exited (" + strconv.Itoa(exitCode(store, container)) + ")"
		if running {
			status = "Up"
		}
		ports := make([]string, 0, len(container.Ports))
		for _, port := range container.Ports {
			ports = append(ports, port.HostAddress+"->"+strconv.Itoa(int(port.GuestPort))+"/"+port.Protocol)
		}
		_, err := fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", container.ID, container.Image,
			shortCommand(container.Argv), age(container.Created), status, strings.Join(ports, ", "), container.Name)
		if err != nil {
			return err
		}
	}
	return w.Flush()
}

// shortCommand is argv in one column of about twenty characters.
func shortCommand(argv []string) string {
	command := strings.Join(argv, " ")
	if len(command) > 20 {
		command = command[:20]
	}
	return command
}

// age is how long ago t was, in Docker's rough words.
func age(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "less than a minute ago"
	case d < time.Hour:
		return fmt.Sprintf("%d minutes ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d hours ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%d days ago", int(d.Hours()/24))
	}
}

// execCmd is lewkit container exec.
type execCmd struct {
	Interactive cmd.Flag               `short:"i" long:"interactive" help:"keep stdin open"`
	TTY         cmd.Flag               `short:"t" long:"tty" help:"allocate a tty"`
	Detach      cmd.Flag               `short:"d" long:"detach" help:"run in the background"`
	Container   cmd.StringArg          `help:"container id or name"`
	Command     cmd.Seq[cmd.StringArg] `help:"command and arguments"`
}

// Description is the command summary.
func (execCmd) Description() string {
	return "run a command in a running container"
}

// Run runs the command over the container's console and waits for it.
func (c *execCmd) Run(ctx context.Context) error {
	if c.Interactive.Value() || c.TTY.Value() || c.Detach.Value() {
		return fmt.Errorf("%w: exec -i, -t, and -d", errs.ErrUnsupported)
	}
	store, err := OpenStore(ctx)
	if err != nil {
		return err
	}
	container, _, err := store.FindContainer(c.Container.Value())
	if err != nil {
		return err
	}
	argv := cmd.Values([]cmd.StringArg(c.Command))
	if len(argv) == 0 {
		return fmt.Errorf("%w: exec command", errs.ErrRequired)
	}
	response, err := call(ctx, store.SocketPath(container), controlRequest{Command: controlExec, Argv: argv})
	if err != nil {
		return err
	}
	fmt.Print(response.Output)
	if response.Exit != 0 {
		return fmt.Errorf("%w: exit %d", ErrExit, response.Exit)
	}
	return nil
}

// logsCmd is lewkit container logs.
type logsCmd struct {
	Follow    cmd.Flag      `short:"f" long:"follow" help:"follow the output"`
	Container cmd.StringArg `help:"container id or name"`
}

// Description is the command summary.
func (logsCmd) Description() string {
	return "print a container's console output"
}

// Run copies the console log to stdout, optionally until the container
// ends.
func (c *logsCmd) Run(ctx context.Context) error {
	store, err := OpenStore(ctx)
	if err != nil {
		return err
	}
	container, _, err := store.FindContainer(c.Container.Value())
	if err != nil {
		return err
	}
	file, err := os.Open(store.LogPath(container))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
	}
	defer file.Close()
	if !c.Follow.Value() {
		_, err = io.Copy(os.Stdout, file)
		return err
	}
	for {
		if _, err := io.Copy(os.Stdout, file); err != nil {
			return err
		}
		if !store.Running(container) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// stopCmd is lewkit container stop.
type stopCmd struct {
	Container cmd.StringArg `help:"container id or name"`
}

// Description is the command summary.
func (stopCmd) Description() string {
	return "stop a running container"
}

// Run stops the container and waits for it.
func (c *stopCmd) Run(ctx context.Context) error {
	store, err := OpenStore(ctx)
	if err != nil {
		return err
	}
	container, _, err := store.FindContainer(c.Container.Value())
	if err != nil {
		return err
	}
	return stopContainer(ctx, store, container)
}

// stopContainer ends a running container, if it is running.
func stopContainer(ctx context.Context, store *Store, container Container) error {
	if !store.Running(container) {
		return nil
	}
	stopCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if _, err := call(stopCtx, store.SocketPath(container), controlRequest{Command: controlStop}); err == nil {
		return waitStopped(stopCtx, store, container)
	}
	pid, err := containerPID(store, container)
	if err != nil {
		return err
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrDaemon, err)
	}
	if err := process.Signal(os.Interrupt); err != nil {
		return fmt.Errorf("%w: %w", ErrDaemon, err)
	}
	return waitStopped(stopCtx, store, container)
}

// waitStopped waits until the container's process is gone.
func waitStopped(ctx context.Context, store *Store, container Container) error {
	for store.Running(container) {
		if err := ctx.Err(); err != nil {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil
}

// rmCmd is lewkit container rm.
type rmCmd struct {
	Force     cmd.Flag      `short:"f" long:"force" help:"stop a running container first"`
	Container cmd.StringArg `help:"container id or name"`
}

// Description is the command summary.
func (rmCmd) Description() string {
	return "remove a container"
}

// Run removes the container, stopping it first with -f.
func (c *rmCmd) Run(ctx context.Context) error {
	store, err := OpenStore(ctx)
	if err != nil {
		return err
	}
	container, _, err := store.FindContainer(c.Container.Value())
	if err != nil {
		return err
	}
	if store.Running(container) {
		if !c.Force.Value() {
			return fmt.Errorf("%w: %s", ErrContainerRunning, container.ID)
		}
		if err := stopContainer(ctx, store, container); err != nil {
			return err
		}
	}
	return store.RemoveContainer(container)
}

// imagesCmd is lewkit container images.
type imagesCmd struct{}

// Description is the command summary.
func (imagesCmd) Description() string {
	return "list images"
}

// Run prints the stored images.
func (imagesCmd) Run(ctx context.Context) error {
	store, err := OpenStore(ctx)
	if err != nil {
		return err
	}
	images, err := store.Images()
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)
	if _, err := fmt.Fprintln(w, "REFERENCE\tDIGEST"); err != nil {
		return err
	}
	for _, image := range images {
		if _, err := fmt.Fprintf(w, "%s\t%s\n", image.Reference, image.Digest); err != nil {
			return err
		}
	}
	return w.Flush()
}

// pullCmd is lewkit container pull.
type pullCmd struct {
	Image cmd.StringArg `help:"image reference"`
}

// Description is the command summary.
func (pullCmd) Description() string {
	return "pull an image from a registry"
}

// Run pulls the image into the store.
func (c *pullCmd) Run(ctx context.Context) error {
	store, err := OpenStore(ctx)
	if err != nil {
		return err
	}
	image, err := store.Pull(ctx, c.Image.Value())
	if err != nil {
		return err
	}
	_, err = fmt.Printf("%s: %s\n", image.Reference, image.Digest)
	return err
}
