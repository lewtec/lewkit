package container

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/lewtec/lewkit/x/test"
	"github.com/stretchr/testify/require"
)

// between is the text after prefix up to suffix.
func between(text, prefix, suffix string) string {
	_, rest, ok := strings.Cut(text, prefix)
	if !ok {
		return ""
	}
	value, _, _ := strings.Cut(rest, suffix)
	return value
}

// markerInput answers an exec line as the guest would: it echoes the line,
// writes the script output, and prints the markers with the nonce.
type markerInput struct {
	console *console
	output  string
	path    string
	code    int
}

func (m markerInput) Write(p []byte) (int, error) {
	line := string(p)
	nonce := between(line, "__lewkit_n=", ";")
	begin := "__LEWKIT_" + nonce + "_BEGIN__"
	end := "__LEWKIT_" + nonce + "_EXIT__"
	m.console.Write([]byte(line))
	m.console.Write([]byte("\r\n" + begin + "\r\n"))
	if err := os.WriteFile(m.path, []byte(m.output), 0o600); err != nil {
		return 0, err
	}
	m.console.Write([]byte(end + strconv.Itoa(m.code) + "\r\n"))
	return len(p), nil
}

func TestConsoleExec(t *testing.T) {
	path := filepath.Join(t.TempDir(), "exec.out")
	console := newConsole()
	input := markerInput{console: console, output: "hello", path: path, code: 3}
	code, err := console.exec(t.Context(), input, "/.lewkit/exec.sh", "/.lewkit/exec.out")
	require.NoError(t, err)
	require.Equal(t, 3, code)
	body, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "hello", string(body))
}

func TestConsoleExecContext(t *testing.T) {
	console := newConsole()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := console.exec(ctx, io.Discard, "/.lewkit/exec.sh", "/.lewkit/exec.out")
	require.ErrorIs(t, err, context.Canceled)
}

func TestLogWriter(t *testing.T) {
	var out strings.Builder
	log := newLogWriter(&out)
	_, err := log.Write([]byte("hello\r\n__lewkit_n=abc; printf\r\n__LEWKIT_abc_BEGIN__\r\npartial"))
	require.NoError(t, err)
	require.Equal(t, "hello\r\n", out.String())
	log.Flush()
	require.Equal(t, "hello\r\npartial", out.String())
}

func TestControlCall(t *testing.T) {
	if runtime.GOOS == "windows" {
		test.Skip(t, "unix sockets need a unix")
	}
	socket := filepath.Join(t.TempDir(), "control.sock")
	listener, err := net.Listen("unix", socket)
	require.NoError(t, err)
	defer listener.Close()
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var request controlRequest
		if err := json.NewDecoder(conn).Decode(&request); err != nil {
			return
		}
		_ = json.NewEncoder(conn).Encode(controlResponse{Output: strings.Join(request.Argv, " "), Exit: 4})
	}()
	response, err := call(t.Context(), socket, controlRequest{Command: controlExec, Argv: []string{"echo", "hi"}})
	require.NoError(t, err)
	require.Equal(t, "echo hi", response.Output)
	require.Equal(t, 4, response.Exit)
}

func TestControlCallMissing(t *testing.T) {
	if runtime.GOOS == "windows" {
		test.Skip(t, "unix sockets need a unix")
	}
	_, err := call(t.Context(), filepath.Join(t.TempDir(), "missing.sock"), controlRequest{})
	require.ErrorIs(t, err, ErrDaemon)
}
