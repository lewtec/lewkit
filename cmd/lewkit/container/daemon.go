package container

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/lewtec/lewkit/x/cmd"
	"github.com/lewtec/lewkit/x/errs"
	"github.com/lewtec/lewkit/x/vm"
)

// daemonCmd runs one detached container: the process that owns its guest
// and answers on its control socket. run starts it.
type daemonCmd struct {
	ID cmd.StringArg `long:"id" help:"container id"`
}

// Description is the command summary.
func (daemonCmd) Description() string {
	return "run a detached container (internal)"
}

// Run serves the container until the guest ends.
func (c *daemonCmd) Run(ctx context.Context) error {
	store, err := OpenStore(ctx)
	if err != nil {
		return err
	}
	container, _, err := store.FindContainer(c.ID.Value())
	if err != nil {
		return err
	}
	image, err := store.FindImage(ctx, container.Image)
	if err != nil {
		return err
	}
	return runDaemon(ctx, store, container, image)
}

// controlCommand is a control socket command.
type controlCommand string

// The control socket commands.
const (
	controlExec   controlCommand = "exec"
	controlStop   controlCommand = "stop"
	controlStatus controlCommand = "status"
)

// controlRequest is one request to a container daemon.
type controlRequest struct {
	Command controlCommand `json:"command"`
	Argv    []string       `json:"argv,omitempty"`
}

// controlResponse is the daemon's answer.
type controlResponse struct {
	Exit   int    `json:"exit,omitempty"`
	Output string `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
}

// call sends one request to the daemon at socket.
func call(ctx context.Context, socket string, request controlRequest) (controlResponse, error) {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", socket)
	if err != nil {
		return controlResponse{}, fmt.Errorf("%w: %w", ErrDaemon, err)
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return controlResponse{}, fmt.Errorf("%w: %w", ErrDaemon, err)
		}
	}
	if err := json.NewEncoder(conn).Encode(request); err != nil {
		return controlResponse{}, fmt.Errorf("%w: %w", ErrDaemon, err)
	}
	var response controlResponse
	if err := json.NewDecoder(conn).Decode(&response); err != nil {
		return controlResponse{}, fmt.Errorf("%w: %w", ErrDaemon, err)
	}
	if response.Error != "" {
		return response, fmt.Errorf("%w: %s", ErrDaemon, response.Error)
	}
	return response, nil
}

// runDaemon boots the container and serves its control socket until the
// guest ends.
func runDaemon(ctx context.Context, store *Store, container Container, image Image) error {
	logFile, err := os.OpenFile(store.LogPath(container), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
	}
	defer logFile.Close()
	pid := strconv.Itoa(os.Getpid()) + "\n"
	if err := os.WriteFile(store.PIDPath(container), []byte(pid), 0o600); err != nil {
		return fmt.Errorf("%w: %w", errs.ErrUnavailable, err)
	}
	defer os.Remove(store.PIDPath(container))
	input, inputWriter := io.Pipe()
	defer inputWriter.Close()
	console := newConsole()
	log := newLogWriter(logFile)
	machine, err := boot(ctx, store, container, image, io.MultiWriter(console, log), input, true)
	if err != nil {
		if writeErr := os.WriteFile(store.ErrorPath(container), []byte(err.Error()+"\n"), 0o600); writeErr != nil {
			return fmt.Errorf("%w: %w", errs.ErrUnavailable, writeErr)
		}
		return err
	}
	_ = os.Remove(store.ErrorPath(container))
	listener, err := net.Listen("unix", store.SocketPath(container))
	if err != nil {
		_ = machine.Stop(context.WithoutCancel(ctx))
		return fmt.Errorf("%w: %w", ErrDaemon, err)
	}
	if err := os.Chmod(store.SocketPath(container), 0o600); err != nil {
		listener.Close()
		_ = machine.Stop(context.WithoutCancel(ctx))
		return fmt.Errorf("%w: %w", ErrDaemon, err)
	}
	server := &controlServer{machine: machine, console: console, input: inputWriter, store: store, container: container}
	go server.serve(ctx, listener)
	waitErr := machine.Wait(ctx)
	log.Flush()
	listener.Close()
	_ = os.Remove(store.SocketPath(container))
	if waitErr != nil && !errors.Is(waitErr, context.Canceled) && ctx.Err() == nil {
		_, _ = fmt.Fprintf(logFile, "lewkit: %v\n", waitErr)
	}
	if container.Remove {
		_ = store.RemoveContainer(container)
	}
	return nil
}

// controlServer answers the daemon's control socket.
type controlServer struct {
	machine   vm.Machine
	console   *console
	input     io.Writer
	store     *Store
	container Container
	execMu    sync.Mutex
	stopped   atomic.Bool
}

// serve accepts requests until listener is closed.
func (s *controlServer) serve(ctx context.Context, listener net.Listener) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		go s.handle(ctx, conn)
	}
}

// handle answers one request on conn.
func (s *controlServer) handle(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	var request controlRequest
	if err := json.NewDecoder(conn).Decode(&request); err != nil {
		return
	}
	switch request.Command {
	case controlStop:
		s.stopped.Store(true)
		_ = json.NewEncoder(conn).Encode(controlResponse{})
		go func() { _ = s.machine.Stop(context.WithoutCancel(ctx)) }()
	case controlStatus:
		_ = json.NewEncoder(conn).Encode(controlResponse{})
	case controlExec:
		s.execMu.Lock()
		response := s.exec(ctx, request.Argv)
		s.execMu.Unlock()
		_ = json.NewEncoder(conn).Encode(response)
	default:
		_ = json.NewEncoder(conn).Encode(controlResponse{Error: "unknown command " + string(request.Command)})
	}
}

// exec runs argv in the container and returns its output and exit code.
func (s *controlServer) exec(ctx context.Context, argv []string) controlResponse {
	if len(argv) == 0 {
		return controlResponse{Error: "empty command"}
	}
	nonce, err := newID()
	if err != nil {
		return controlResponse{Error: err.Error()}
	}
	name := "exec-" + nonce
	scriptPath := filepath.Join(s.store.StateDir(s.container), name+".sh")
	outputPath := filepath.Join(s.store.StateDir(s.container), name+".out")
	if err := os.WriteFile(scriptPath, commandScript(s.container, argv), 0o700); err != nil {
		return controlResponse{Error: err.Error()}
	}
	defer os.Remove(scriptPath)
	defer os.Remove(outputPath)
	code, err := s.console.exec(ctx, s.input, "/.lewkit/"+name+".sh", "/state/"+name+".out")
	if err != nil {
		return controlResponse{Error: err.Error()}
	}
	body, err := os.ReadFile(outputPath)
	if err != nil {
		return controlResponse{Exit: code, Error: err.Error()}
	}
	return controlResponse{Exit: code, Output: string(body)}
}

// consoleLimit caps the console output kept for exec.
const consoleLimit = 4 << 20

// console keeps the guest console output for the exec that reads it.
type console struct {
	mu   sync.Mutex
	cond *sync.Cond
	data []byte
}

// newConsole returns an empty console.
func newConsole() *console {
	c := &console{}
	c.cond = sync.NewCond(&c.mu)
	return c
}

// Write keeps the output and always succeeds.
func (c *console) Write(p []byte) (int, error) {
	c.mu.Lock()
	c.data = append(c.data, p...)
	if len(c.data) > consoleLimit {
		c.data = append([]byte(nil), c.data[len(c.data)-consoleLimit:]...)
	}
	c.cond.Broadcast()
	c.mu.Unlock()
	return len(p), nil
}

// exec runs the guest script at script, whose output the guest writes to
// output, and returns its exit code. The guest prints markers around it,
// with a nonce made here, so the echoed command line cannot be mistaken
// for them.
func (c *console) exec(ctx context.Context, input io.Writer, script, output string) (int, error) {
	nonce, err := newID()
	if err != nil {
		return 0, err
	}
	begin := "__LEWKIT_" + nonce + "_BEGIN__"
	end := "__LEWKIT_" + nonce + "_EXIT__"
	line := "__lewkit_n=" + nonce +
		"; printf '%s\\n' \"__LEWKIT_${__lewkit_n}_BEGIN__\"" +
		"; /bin/busybox chroot /root /bin/sh " + script + " >" + output + " 2>&1" +
		"; printf '%s%s\\n' \"__LEWKIT_${__lewkit_n}_EXIT__\" $?"
	c.mu.Lock()
	c.data = nil
	c.mu.Unlock()
	if _, err := io.WriteString(input, line+"\n"); err != nil {
		return 0, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	stop := context.AfterFunc(ctx, func() {
		c.mu.Lock()
		c.cond.Broadcast()
		c.mu.Unlock()
	})
	defer stop()
	for {
		text := string(c.data)
		if i := strings.Index(text, begin); i >= 0 {
			rest := text[i+len(begin):]
			if j := strings.Index(rest, end); j >= 0 {
				codeText := rest[j+len(end):]
				if k := strings.IndexByte(codeText, '\n'); k >= 0 {
					code, err := strconv.Atoi(strings.TrimSpace(codeText[:k]))
					if err != nil {
						code = 1
					}
					return code, nil
				}
			}
		}
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		c.cond.Wait()
	}
}

// logWriter writes the guest console to the container log, without the
// lines that the exec channel prints.
type logWriter struct {
	out io.Writer
	buf []byte
}

// newLogWriter returns a writer that filters the exec channel out of out.
func newLogWriter(out io.Writer) *logWriter {
	return &logWriter{out: out}
}

// Write passes complete lines to out, holding partial ones.
func (w *logWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		line := w.buf[:i+1]
		w.buf = w.buf[i+1:]
		if plumbingLine(line) {
			continue
		}
		if _, err := w.out.Write(line); err != nil {
			return 0, err
		}
	}
}

// Flush writes a last line that has no newline.
func (w *logWriter) Flush() {
	if len(w.buf) == 0 {
		return
	}
	if !plumbingLine(w.buf) {
		_, _ = w.out.Write(w.buf)
	}
	w.buf = nil
}

// plumbingLine reports whether line is part of the exec channel.
func plumbingLine(line []byte) bool {
	text := strings.TrimLeft(string(line), "\r")
	return strings.HasPrefix(text, "__lewkit_n=") || strings.HasPrefix(text, "__LEWKIT_")
}
