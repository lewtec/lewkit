package container

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/lewtec/lewkit/x/cmd"
	"github.com/lewtec/lewkit/x/daemon"
	"github.com/lewtec/lewkit/x/errs"
	"github.com/lewtec/lewkit/x/vm"
	"golang.org/x/term"
)

// backend is the VM backend that runs containers.
const backend = "roomette"

// The virtiofs tags and guest files that the init script uses.
const (
	shareImage  = "image"
	shareState  = "state"
	shareVolume = "vol"
	entryFile   = "entry.sh"
)

// runCmd is lewkit container run.
type runCmd struct {
	Interactive cmd.Flag               `short:"i" long:"interactive" help:"keep stdin open"`
	TTY         cmd.Flag               `short:"t" long:"tty" help:"allocate a tty"`
	Detach      cmd.Flag               `short:"d" long:"detach" help:"run in the background"`
	Remove      cmd.Flag               `long:"rm" help:"remove the container when it exits"`
	Env         []cmd.StringArg        `short:"e" long:"env" help:"set an environment variable"`
	Volume      []cmd.StringArg        `short:"v" long:"volume" help:"mount a host directory, host:guest[:ro]"`
	Workdir     cmd.StringArg          `short:"w" long:"workdir" default:"" help:"working directory"`
	Publish     []cmd.StringArg        `short:"p" long:"publish" help:"publish a port, [ip:]host:guest[/tcp|/udp]"`
	Name        cmd.StringArg          `long:"name" default:"" help:"container name"`
	Entrypoint  cmd.StringArg          `long:"entrypoint" default:"" help:"override the image entrypoint"`
	Memory      cmd.IntArg[int64]      `long:"memory" default:"0" help:"memory in bytes"`
	CPUs        cmd.IntArg[int]        `long:"cpus" default:"0" help:"cpu count"`
	Image       cmd.StringArg          `help:"image reference"`
	Command     cmd.Seq[cmd.StringArg] `help:"command and arguments"`
}

// Description is the command summary.
func (runCmd) Description() string {
	return "run a command in a new container"
}

// Run creates a container and runs it, in the foreground or, with -d, in a
// daemon that owns the guest.
func (c *runCmd) Run(ctx context.Context) error {
	if c.TTY.Value() && !c.Interactive.Value() {
		return fmt.Errorf("%w: -t needs -i", errs.ErrInvalid)
	}
	store, err := OpenStore(ctx)
	if err != nil {
		return err
	}
	image, err := c.image(ctx, store)
	if err != nil {
		return err
	}
	container, err := c.newContainer(image)
	if err != nil {
		return err
	}
	if err := store.CreateContainer(container); err != nil {
		return err
	}
	if c.Detach.Value() {
		return c.detach(ctx, store, container)
	}
	defer func() { _ = store.RemoveContainer(container) }()
	return c.foreground(ctx, store, container, image)
}

// image returns the image for the command, pulling it when it is not
// stored.
func (c *runCmd) image(ctx context.Context, store *Store) (Image, error) {
	reference := c.Image.Value()
	if reference == "" {
		return Image{}, fmt.Errorf("%w: run needs one", ErrImageRequired)
	}
	image, err := store.FindImage(ctx, reference)
	if err == nil {
		return image, nil
	}
	if !errors.Is(err, ErrImageNotFound) {
		return Image{}, err
	}
	return store.Pull(ctx, reference)
}

// newContainer records the command line as a container.
func (c *runCmd) newContainer(image Image) (Container, error) {
	id, err := newID()
	if err != nil {
		return Container{}, err
	}
	name := c.Name.Value()
	if name == "" {
		name = id
	}
	if strings.ContainsAny(name, "/ \t\n") {
		return Container{}, fmt.Errorf("%w: name %q", errs.ErrInvalid, name)
	}
	argv, err := c.argv(image)
	if err != nil {
		return Container{}, err
	}
	env, err := mergeEnv(image.Env, cmd.Values(c.Env))
	if err != nil {
		return Container{}, err
	}
	volumes, err := parseVolumes(cmd.Values(c.Volume))
	if err != nil {
		return Container{}, err
	}
	ports, err := parsePorts(cmd.Values(c.Publish))
	if err != nil {
		return Container{}, err
	}
	workdir := c.Workdir.Value()
	if workdir == "" {
		workdir = image.WorkingDir
	}
	if workdir == "" {
		workdir = "/"
	}
	if !path.IsAbs(workdir) {
		return Container{}, fmt.Errorf("%w: workdir %q", errs.ErrInvalid, workdir)
	}
	return Container{
		ID:          id,
		Name:        name,
		Image:       image.Reference,
		Argv:        argv,
		Env:         env,
		Workdir:     workdir,
		Volumes:     volumes,
		Ports:       ports,
		Interactive: c.Interactive.Value(),
		TTY:         c.TTY.Value(),
		Remove:      c.Remove.Value(),
		Detached:    c.Detach.Value(),
		Created:     time.Now(),
		Memory:      c.Memory.Value(),
		CPUs:        c.CPUs.Value(),
	}, nil
}

// argv is the program that the container runs: the entrypoint and the
// command, from the image or the command line.
func (c *runCmd) argv(image Image) ([]string, error) {
	command := cmd.Values([]cmd.StringArg(c.Command))
	var argv []string
	if override := c.Entrypoint.Value(); override != "" {
		// --entrypoint drops the image command, as Docker does.
		argv = append(argv, override)
		argv = append(argv, command...)
	} else {
		argv = append(argv, image.Entrypoint...)
		if len(command) > 0 {
			argv = append(argv, command...)
		} else {
			argv = append(argv, image.Cmd...)
		}
	}
	if len(argv) == 0 {
		return nil, fmt.Errorf("%w: image %s has no entrypoint or command", ErrNoCommand, image.Reference)
	}
	return argv, nil
}

// detach starts the container's daemon and prints the container id.
func (c *runCmd) detach(ctx context.Context, store *Store, container Container) error {
	if err := daemon.Self(ctx, "container", "daemon", "--id", container.ID); err != nil {
		_ = store.RemoveContainer(container)
		return fmt.Errorf("%w: %w", ErrDaemon, err)
	}
	if err := waitDaemon(ctx, store, container); err != nil {
		return err
	}
	_, err := fmt.Println(container.ID)
	return err
}

// waitDaemon waits until the daemon listens, fails, or the container ends.
func waitDaemon(ctx context.Context, store *Store, container Container) error {
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, err := os.Stat(store.SocketPath(container)); err == nil {
			return nil
		}
		if body, err := os.ReadFile(store.ErrorPath(container)); err == nil {
			return fmt.Errorf("%w: %s", ErrDaemon, strings.TrimSpace(string(body)))
		}
		if _, err := os.Stat(store.ExitPath(container)); err == nil {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%w: no answer from %s", ErrDaemon, container.ID)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// foreground runs the container in this process, with its console on the
// terminal.
func (c *runCmd) foreground(ctx context.Context, store *Store, container Container, image Image) error {
	logFile, err := os.OpenFile(store.LogPath(container), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
	}
	defer logFile.Close()
	var input io.Reader
	if c.Interactive.Value() {
		input = os.Stdin
	}
	if c.TTY.Value() {
		state, err := term.MakeRaw(int(os.Stdin.Fd()))
		if err != nil {
			return fmt.Errorf("%w: %w", errs.ErrInvalid, err)
		}
		defer func() { _ = term.Restore(int(os.Stdin.Fd()), state) }()
	}
	machine, err := boot(ctx, store, container, image, io.MultiWriter(os.Stdout, logFile), input, false)
	if err != nil {
		return err
	}
	waitErr := machine.Wait(ctx)
	if waitErr != nil && ctx.Err() != nil {
		_ = machine.Stop(context.WithoutCancel(ctx))
	}
	if waitErr != nil {
		return waitErr
	}
	code := exitCode(store, container)
	if code != 0 {
		return fmt.Errorf("%w: exit %d", ErrExit, code)
	}
	return nil
}

// boot starts the container's guest.
func boot(ctx context.Context, store *Store, container Container, image Image, console io.Writer, input io.Reader, daemonMode bool) (vm.Machine, error) {
	shares := []vm.Share{
		{Tag: shareImage, Path: image.Rootfs, ReadOnly: true},
		{Tag: shareState, Path: store.StateDir(container)},
	}
	for i, volume := range container.Volumes {
		if !volume.ReadOnly {
			if err := os.MkdirAll(volume.Host, 0o755); err != nil {
				return nil, fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
			}
		}
		shares = append(shares, vm.Share{Tag: fmt.Sprintf("%s%d", shareVolume, i), Path: volume.Host, ReadOnly: volume.ReadOnly})
	}
	network := &vm.Network{}
	for _, port := range container.Ports {
		protocol, err := vm.ParseProtocol(port.Protocol)
		if err != nil {
			return nil, err
		}
		network.Publish = append(network.Publish, vm.Port{Protocol: protocol, HostAddress: port.HostAddress, GuestPort: port.GuestPort})
	}
	entry := entryScript(container)
	if err := os.WriteFile(filepath.Join(store.StateDir(container), entryFile), entry, 0o700); err != nil {
		return nil, fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
	}
	return vm.Start(ctx, backend, vm.Config{
		InitFiles:    map[string][]byte{"init": initScript(container, daemonMode)},
		Shares:       shares,
		Network:      network,
		Console:      console,
		ConsoleInput: input,
		Memory:       container.Memory,
		CPUs:         container.CPUs,
	})
}

// initScript is the guest's first program: it mounts the image and state
// shares, builds the container's root over them, and runs the entry script.
func initScript(container Container, daemonMode bool) []byte {
	var b strings.Builder
	b.WriteString("#!/bin/busybox sh\n")
	b.WriteString(initSetup)
	b.WriteString(initNetwork)
	for i, volume := range container.Volumes {
		target := "/root" + volume.Guest
		fmt.Fprintf(&b, "mkdir -p %s\n", shellQuote(target))
		options := ""
		if volume.ReadOnly {
			options = " -o ro"
		}
		fmt.Fprintf(&b, "$bb mount -t virtiofs%s %s%d %s || fail volume\n", options, shareVolume, i, shellQuote(target))
	}
	fmt.Fprintf(&b, "mkdir -p %s 2>/dev/null\n", shellQuote("/root"+container.Workdir))
	if daemonMode {
		b.WriteString(initDaemonEntry)
	} else {
		b.WriteString(initDirectEntry)
	}
	return []byte(b.String())
}

// initSetup mounts the shares and assembles the container root.
const initSetup = `
bb=/bin/busybox
fail() {
	echo "lewkit: $1"
	$bb poweroff -f
	while :; do $bb sleep 3600; done
}
$bb mount -t proc proc /proc
$bb mount -t devtmpfs dev /dev 2>/dev/null
mkdir -p /image /state /root /overlay
$bb mount -t virtiofs image /image || fail image
$bb mount -t virtiofs state /state || fail state
$bb mount -t tmpfs tmpfs /overlay || fail overlay
mkdir -p /overlay/upper /overlay/work
$bb mount -t overlay overlay -o lowerdir=/image,upperdir=/overlay/upper,workdir=/overlay/work /root || fail root
mkdir -p /root/proc /root/dev /root/sys /root/tmp /root/.lewkit /root/etc
$bb mount -t proc proc /root/proc
$bb mount -t devtmpfs dev /root/dev
mkdir -p /root/dev/pts /root/dev/shm
$bb mount -t devpts devpts /root/dev/pts
$bb mount -t tmpfs tmpfs /root/dev/shm
$bb mount -t sysfs sys /root/sys 2>/dev/null
$bb chmod 1777 /root/tmp /root/dev/shm 2>/dev/null
$bb mount --bind /state /root/.lewkit
ln -sf /proc/self/fd /root/dev/fd
ln -sf /proc/self/fd/0 /root/dev/stdin
ln -sf /proc/self/fd/1 /root/dev/stdout
ln -sf /proc/self/fd/2 /root/dev/stderr
rm -f /root/etc/hosts
printf '127.0.0.1 localhost\n::1 localhost\n' > /root/etc/hosts
`

// initNetwork configures eth0 from the kernel command line, which the VMM
// writes as ip=client:server:gateway:mask:host:device:autoconf:dns.
const initNetwork = `
p_field=
p_rest=
p_take() {
	p_field=
	case "$p_rest" in
	\[*)
		p_field=${p_rest#\[}
		p_field=${p_field%%\]*}
		p_rest=${p_rest#*\]}
		p_rest=${p_rest#:}
		;;
	*)
		p_field=${p_rest%%:*}
		case "$p_rest" in
		*:*) p_rest=${p_rest#*:} ;;
		*) p_rest= ;;
		esac
		;;
	esac
}
net_ip() {
	p_rest=$1
	p_take
	client=$p_field
	p_take
	p_take
	gateway=$p_field
	p_take
	mask=$p_field
	p_take
	p_take
	p_take
	p_take
	dns0=$p_field
	case "$client" in
	*:*)
		[ -n "$client" ] && $bb ip -6 addr add "$client/$mask" dev eth0 2>/dev/null
		[ -n "$gateway" ] && $bb ip -6 route add default via "$gateway" dev eth0 2>/dev/null
		;;
	*)
		[ -n "$client" ] && $bb ip addr add "$client/$mask" dev eth0 2>/dev/null
		[ -n "$gateway" ] && $bb ip route add default via "$gateway" dev eth0 2>/dev/null
		[ -n "$dns0" ] && dns=$dns0
		;;
	esac
}
net_up() {
	dns=
	$bb ip link set lo up
	$bb ip link set eth0 up 2>/dev/null
	echo 0 > /proc/sys/net/ipv6/conf/eth0/accept_dad 2>/dev/null
	echo 0 > /proc/sys/net/ipv6/conf/eth0/accept_ra 2>/dev/null
	for arg in $($bb cat /proc/cmdline 2>/dev/null); do
		case "$arg" in
		ip=*) net_ip "${arg#ip=}" ;;
		esac
	done
	if [ -n "$dns" ]; then
		rm -f /root/etc/resolv.conf
		echo "nameserver $dns" > /root/etc/resolv.conf
	fi
}
net_up
`

// initDirectEntry runs the container in the foreground, for run without -d.
const initDirectEntry = `
$bb chroot /root /bin/sh /.lewkit/entry.sh
code=$?
echo $code > /state/exit
$bb sync
$bb poweroff -f
while :; do $bb sleep 3600; done
`

// initDaemonEntry runs the container in the background and reads console
// lines, each one an exec, for the daemon.
const initDaemonEntry = `
(
	$bb chroot /root /bin/sh /.lewkit/entry.sh </dev/null
	code=$?
	echo $code > /state/exit
	$bb sync
	$bb poweroff -f
) &
while IFS= read -r line; do
	$bb sh -c "$line"
done
while :; do $bb sleep 3600; done
`

// entryScript is the script that runs the container's argv in its working
// directory and environment.
func entryScript(container Container) []byte {
	return commandScript(container, container.Argv)
}

// commandScript is a script that runs argv in the container's working
// directory and environment.
func commandScript(container Container, argv []string) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "cd %s || exit 126\n", shellQuote(container.Workdir))
	for _, entry := range container.Env {
		key, value, _ := strings.Cut(entry, "=")
		fmt.Fprintf(&b, "export %s=%s\n", key, shellQuote(value))
	}
	for i, arg := range argv {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(shellQuote(arg))
	}
	b.WriteByte('\n')
	return []byte(b.String())
}

// shellQuote quotes text for a POSIX shell.
func shellQuote(text string) string {
	if text == "" {
		return "''"
	}
	safe := true
	for _, r := range text {
		if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_./:-=@+,", r) {
			safe = false
			break
		}
	}
	if safe {
		return text
	}
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}

// exitCode reads the exit code the guest wrote. A guest that wrote none,
// such as one that was stopped, is 137, as Docker reports a killed one.
func exitCode(store *Store, container Container) int {
	body, err := os.ReadFile(store.ExitPath(container))
	if err != nil {
		return 137
	}
	code, err := strconv.Atoi(strings.TrimSpace(string(body)))
	if err != nil || code < 0 || code > 255 {
		return 137
	}
	return code
}

// mergeEnv applies the command line's NAME=VALUE entries over the image's.
func mergeEnv(base []string, overrides []string) ([]string, error) {
	env := append([]string(nil), base...)
	for _, override := range overrides {
		key, value, ok := strings.Cut(override, "=")
		if !ok || key == "" {
			return nil, fmt.Errorf("%w: %s", ErrInvalidEnv, override)
		}
		replaced := false
		for i, entry := range env {
			if strings.HasPrefix(entry, key+"=") {
				env[i] = key + "=" + value
				replaced = true
				break
			}
		}
		if !replaced {
			env = append(env, key+"="+value)
		}
	}
	return env, nil
}

// parseVolumes reads -v values: host:guest[:ro]. The mode and the guest
// come off the right, so the host may hold a colon, as a Windows drive
// does.
func parseVolumes(values []string) ([]Volume, error) {
	volumes := make([]Volume, 0, len(values))
	for _, value := range values {
		spec := value
		volume := Volume{}
		if i := strings.LastIndex(spec, ":"); i >= 0 {
			switch spec[i+1:] {
			case "ro":
				volume.ReadOnly = true
				spec = spec[:i]
			case "rw":
				spec = spec[:i]
			}
		}
		i := strings.LastIndex(spec, ":")
		if i < 0 {
			return nil, fmt.Errorf("%w: %s", ErrInvalidVolume, value)
		}
		volume.Host, volume.Guest = spec[:i], spec[i+1:]
		if volume.Host == "" || volume.Guest == "" || !path.IsAbs(volume.Guest) {
			return nil, fmt.Errorf("%w: %s", ErrInvalidVolume, value)
		}
		host, err := filepath.Abs(volume.Host)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidVolume, err)
		}
		volume.Host = host
		volumes = append(volumes, volume)
	}
	return volumes, nil
}

// parsePorts reads -p values: [ip:]host:guest[/tcp|/udp].
func parsePorts(values []string) ([]Port, error) {
	ports := make([]Port, 0, len(values))
	for _, value := range values {
		spec := value
		protocol := "tcp"
		if i := strings.LastIndex(spec, "/"); i >= 0 {
			protocol = spec[i+1:]
			spec = spec[:i]
		}
		if _, err := vm.ParseProtocol(protocol); err != nil {
			return nil, fmt.Errorf("%w: %s", ErrInvalidPort, value)
		}
		port := Port{Protocol: protocol}
		parts := strings.Split(spec, ":")
		var text string
		switch len(parts) {
		case 1:
			port.HostAddress = ":" + parts[0]
			text = parts[0]
		case 2:
			port.HostAddress = ":" + parts[0]
			text = parts[1]
		case 3:
			port.HostAddress = parts[0] + ":" + parts[1]
			text = parts[2]
		default:
			return nil, fmt.Errorf("%w: %s", ErrInvalidPort, value)
		}
		guest, err := strconv.ParseUint(text, 10, 16)
		if err != nil || guest == 0 {
			return nil, fmt.Errorf("%w: %s", ErrInvalidPort, value)
		}
		port.GuestPort = uint16(guest)
		ports = append(ports, port)
	}
	return ports, nil
}
