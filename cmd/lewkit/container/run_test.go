package container

import (
	"os"
	"strings"
	"testing"

	"github.com/lewtec/lewkit/x/cmd"
	"github.com/lewtec/lewkit/x/errs"
	"github.com/stretchr/testify/require"
)

func TestParseVolumes(t *testing.T) {
	volumes, err := parseVolumes([]string{"/tmp:/data", "/src:/app:ro", "/cache:/cache:rw"})
	require.NoError(t, err)
	require.Len(t, volumes, 3)
	require.Equal(t, "/data", volumes[0].Guest)
	require.False(t, volumes[0].ReadOnly)
	require.True(t, volumes[1].ReadOnly)
	require.False(t, volumes[2].ReadOnly)
	for _, volume := range volumes {
		require.True(t, strings.HasPrefix(volume.Host, "/"), volume.Host)
	}
	for _, bad := range []string{"only", ":/data", "host:relative", "a:b:bad"} {
		_, err := parseVolumes([]string{bad})
		require.ErrorIs(t, err, ErrInvalidVolume, bad)
	}
}

func TestParsePorts(t *testing.T) {
	ports, err := parsePorts([]string{"8080:80", "127.0.0.1:9090:90/udp", "53"})
	require.NoError(t, err)
	require.Equal(t, Port{Protocol: "tcp", HostAddress: ":8080", GuestPort: 80}, ports[0])
	require.Equal(t, Port{Protocol: "udp", HostAddress: "127.0.0.1:9090", GuestPort: 90}, ports[1])
	require.Equal(t, Port{Protocol: "tcp", HostAddress: ":53", GuestPort: 53}, ports[2])
	for _, bad := range []string{"8080:80/sctp", "8080:0", "a:b:c:d", "8080:99999"} {
		_, err := parsePorts([]string{bad})
		require.ErrorIs(t, err, ErrInvalidPort, bad)
	}
}

func TestMergeEnv(t *testing.T) {
	env, err := mergeEnv([]string{"PATH=/bin", "HOME=/root"}, []string{"HOME=/home", "LANG=C"})
	require.NoError(t, err)
	require.Equal(t, []string{"PATH=/bin", "HOME=/home", "LANG=C"}, env)
	_, err = mergeEnv(nil, []string{"NOEQUALS"})
	require.ErrorIs(t, err, ErrInvalidEnv)
	_, err = mergeEnv(nil, []string{"=value"})
	require.ErrorIs(t, err, ErrInvalidEnv)
}

func TestShellQuote(t *testing.T) {
	require.Equal(t, "plain-1.2/3", shellQuote("plain-1.2/3"))
	require.Equal(t, "''", shellQuote(""))
	require.Equal(t, "'a b'", shellQuote("a b"))
	require.Equal(t, `'it'\''s'`, shellQuote("it's"))
}

func TestEntryScript(t *testing.T) {
	container := Container{
		Argv:    []string{"/bin/echo", "hello world"},
		Env:     []string{"A=1", "B=x y"},
		Workdir: "/app",
	}
	script := string(entryScript(container))
	require.Contains(t, script, "cd /app || exit 126")
	require.Contains(t, script, "export A=1")
	require.Contains(t, script, "export B='x y'")
	require.Contains(t, script, "/bin/echo 'hello world'")
}

func TestInitScript(t *testing.T) {
	container := Container{
		Workdir: "/app",
		Volumes: []Volume{
			{Host: "/tmp", Guest: "/data"},
			{Host: "/src", Guest: "/src", ReadOnly: true},
		},
	}
	daemonScript := string(initScript(container, true))
	require.Contains(t, daemonScript, "mount -t virtiofs image /image")
	require.Contains(t, daemonScript, "mount -t virtiofs state /state")
	require.Contains(t, daemonScript, "mount -t overlay overlay")
	require.Contains(t, daemonScript, "mount -t virtiofs vol0 /root/data")
	require.Contains(t, daemonScript, "mount -t virtiofs -o ro vol1 /root/src")
	require.Contains(t, daemonScript, "while IFS= read -r line")
	directScript := string(initScript(container, false))
	require.NotContains(t, directScript, "while IFS= read -r line")
	require.Contains(t, directScript, "chroot /root /bin/sh /.lewkit/entry.sh")
}

func TestExitCode(t *testing.T) {
	store := &Store{Root: t.TempDir()}
	container := Container{ID: "abc"}
	require.NoError(t, os.MkdirAll(store.StateDir(container), 0o700))
	require.Equal(t, 137, exitCode(store, container))
	require.NoError(t, os.WriteFile(store.ExitPath(container), []byte("7\n"), 0o600))
	require.Equal(t, 7, exitCode(store, container))
	require.NoError(t, os.WriteFile(store.ExitPath(container), []byte("bogus"), 0o600))
	require.Equal(t, 137, exitCode(store, container))
}

func TestArgv(t *testing.T) {
	image := Image{Reference: "test:1", Entrypoint: []string{"/entry"}, Cmd: []string{"default"}}
	commandArg := func(text string) cmd.StringArg {
		var arg cmd.StringArg
		require.NoError(t, arg.Parse(text))
		return arg
	}
	run := &runCmd{}
	argv, err := run.argv(image)
	require.NoError(t, err)
	require.Equal(t, []string{"/entry", "default"}, argv)
	run.Command = cmd.Seq[cmd.StringArg]{commandArg("echo"), commandArg("hi")}
	argv, err = run.argv(image)
	require.NoError(t, err)
	require.Equal(t, []string{"/entry", "echo", "hi"}, argv)
	require.NoError(t, run.Entrypoint.Parse("/bin/sh"))
	argv, err = run.argv(image)
	require.NoError(t, err)
	require.Equal(t, []string{"/bin/sh", "echo", "hi"}, argv)
	empty := &runCmd{}
	_, err = empty.argv(Image{Reference: "empty:1"})
	require.ErrorIs(t, err, ErrNoCommand)
}

func TestNewContainer(t *testing.T) {
	run := &runCmd{}
	require.NoError(t, run.Image.Parse("alpine"))
	require.NoError(t, run.Name.Parse("web"))
	require.NoError(t, run.Workdir.Parse("/srv"))
	require.NoError(t, run.Memory.Parse("1048576"))
	require.NoError(t, run.CPUs.Parse("2"))
	require.NoError(t, run.Interactive.Count(1))
	container, err := run.newContainer(Image{
		Reference: "docker.io/library/alpine:latest",
		Env:       []string{"PATH=/bin"},
		Cmd:       []string{"sh"},
	})
	require.NoError(t, err)
	require.Equal(t, "web", container.Name)
	require.Equal(t, "/srv", container.Workdir)
	require.Equal(t, int64(1048576), container.Memory)
	require.Equal(t, 2, container.CPUs)
	require.True(t, container.Interactive)
	require.Equal(t, []string{"sh"}, container.Argv)
	require.NotEmpty(t, container.ID)
	require.False(t, container.Created.IsZero())
}

func TestNewContainerErrors(t *testing.T) {
	run := &runCmd{}
	require.NoError(t, run.Name.Parse("bad name"))
	_, err := run.newContainer(Image{Reference: "test:1", Cmd: []string{"sh"}})
	require.ErrorIs(t, err, errs.ErrInvalid)
	run = &runCmd{}
	require.NoError(t, run.Workdir.Parse("relative"))
	_, err = run.newContainer(Image{Reference: "test:1", Cmd: []string{"sh"}})
	require.ErrorIs(t, err, errs.ErrInvalid)
}
