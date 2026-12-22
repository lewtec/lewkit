package driver

import (
	"context"
	"io"
	"os"
	"strings"
	"sync"

	execdriver "github.com/lewtec/lewkit/x/driver/exec"
	"github.com/lewtec/lewkit/x/taskgroup"
	lewtool "github.com/lewtec/lewkit/x/tool"
	_ "github.com/lewtec/lewkit/x/tool/github"
	_ "github.com/lewtec/lewkit/x/tool/registry"
	_ "github.com/lewtec/lewkit/x/tool/registry/mise"
	"github.com/lewtec/lewkit/x/workflow"
	makefile "github.com/lewtec/lewkit/x/workflow/make"
	"github.com/lewtec/lewkit/x/workflow/ninja"
)

const (
	// InteractiveEnv marks child processes whose recipes own the terminal.
	InteractiveEnv       = "LEWKIT_INTERACTIVE"
	legacyInteractiveEnv = "MODOT_INTERACTIVE"
)

type interactiveKey struct{}

// WithInteractive marks ctx so commands use direct terminal stdio.
func WithInteractive(ctx context.Context) context.Context {
	return context.WithValue(ctx, interactiveKey{}, true)
}

// Interactive reports whether ctx or the environment requests direct terminal stdio.
func Interactive(ctx context.Context) bool {
	if interactive, ok := ctx.Value(interactiveKey{}).(bool); ok && interactive {
		return true
	}
	return os.Getenv(InteractiveEnv) == "1" || os.Getenv(legacyInteractiveEnv) == "1"
}

// ToolResolver resolves a provider binary alias to an executable path.
type ToolResolver func(ctx context.Context, root, name, binary string) (string, error)

// ShellResolver resolves the default shell path.
type ShellResolver func(ctx context.Context) (string, error)

var (
	hooksMu       sync.RWMutex
	toolResolver  ToolResolver  = defaultToolResolver
	shellResolver ShellResolver = defaultShellResolver
)

func defaultToolResolver(ctx context.Context, root, name, binary string) (string, error) {
	ref, ok := defaultToolRef(name)
	if !ok {
		return execdriver.Which(ctx, binary)
	}
	spec, err := lewtool.LockSpec(root, ref)
	if err != nil {
		return "", err
	}
	store, err := lewtool.OpenReleaseCache()
	if err != nil {
		return "", err
	}
	return store.Ensure(ctx, spec, binary)
}

// defaultToolRef maps provider binaries to the x/tool spec lewkit installs
// when no host resolver overrides the lookup.
func defaultToolRef(name string) (string, bool) {
	switch name {
	case "mise":
		return "registry:mise", true
	case "taskfile", "task":
		return "github:go-task/task", true
	default:
		return "", false
	}
}

func defaultShellResolver(context.Context) (string, error) {
	return "sh", nil
}

// SetToolResolver sets the provider binary resolver. Nil restores the default
// resolver, which pins mise and taskfile through x/tool and falls back to PATH.
func SetToolResolver(fn ToolResolver) {
	hooksMu.Lock()
	defer hooksMu.Unlock()
	if fn == nil {
		toolResolver = defaultToolResolver
		return
	}
	toolResolver = fn
}

// ResolveTool resolves a provider binary using the configured resolver.
func ResolveTool(ctx context.Context, root, name, binary string) (string, error) {
	hooksMu.RLock()
	fn := toolResolver
	hooksMu.RUnlock()
	return fn(ctx, root, name, binary)
}

// SetShellResolver sets the shell resolver used by the x provider. Nil restores sh.
func SetShellResolver(fn ShellResolver) {
	hooksMu.Lock()
	defer hooksMu.Unlock()
	if fn == nil {
		shellResolver = defaultShellResolver
		return
	}
	shellResolver = fn
}

// ResolveShell resolves the default shell path.
func ResolveShell(ctx context.Context) string {
	hooksMu.RLock()
	fn := shellResolver
	hooksMu.RUnlock()
	path, err := fn(ctx)
	if err != nil || strings.TrimSpace(path) == "" {
		return "sh"
	}
	return path
}

// CommandTask is a workflow task that runs one external process directly,
// without a shell, wiring stdio to the terminal or the taskgroup line writer.
type CommandTask struct {
	Name string
	Args []string
	Dir  string
	Env  []string
}

// String names the command in progress output.
func (c CommandTask) String() string {
	if len(c.Args) == 0 {
		return c.Name
	}
	return c.Name + " " + strings.Join(c.Args, " ")
}

// Run executes the process.
func (c CommandTask) Run(ctx context.Context, _ *taskgroup.Status) error {
	return RunCommandEnv(ctx, c.Dir, c.Name, c.Env, c.Args...)
}

// SingleStep builds a one-step phony workflow plan around task.
func SingleStep(root, name, description string, task workflow.Task) Plan {
	if strings.TrimSpace(description) == "" {
		description = name
	}
	graph := workflow.Graph{
		Dir:      root,
		Defaults: []string{name},
		Steps: []workflow.Step{{
			Name:  name,
			Desc:  description,
			Dir:   root,
			Phony: true,
			Tasks: []workflow.Task{task},
		}},
	}
	return Plan{Graph: graph, Targets: []string{name}}
}

// MakePlan loads a makefile and builds its workflow graph.
func MakePlan(ctx context.Context, file, dir string, assigns, targets []string) (Plan, error) {
	parsed, err := makefile.Load(ctx, file, dir, assigns, targets)
	if err != nil {
		return Plan{}, err
	}
	graph, err := parsed.Graph(ctx, targets)
	if err != nil {
		return Plan{}, err
	}
	return Plan{Graph: graph, Targets: targets}, nil
}

// NinjaPlan loads a ninja file and builds its workflow graph.
func NinjaPlan(ctx context.Context, file, dir string, targets []string) (Plan, error) {
	parsed, err := ninja.Load(ctx, file, dir)
	if err != nil {
		return Plan{}, err
	}
	graph, err := parsed.Graph(targets)
	if err != nil {
		return Plan{}, err
	}
	return Plan{Graph: graph, Targets: targets}, nil
}

// RunMake loads a makefile and runs targets through the workflow graph.
func RunMake(ctx context.Context, file, dir string, assigns, targets []string) error {
	plan, err := MakePlan(ctx, file, dir, assigns, targets)
	if err != nil {
		return err
	}
	return RunPlan(ctx, plan)
}

// RunNinja loads a ninja file and runs targets through the workflow graph.
func RunNinja(ctx context.Context, file, dir string, targets []string) error {
	plan, err := NinjaPlan(ctx, file, dir, targets)
	if err != nil {
		return err
	}
	return RunPlan(ctx, plan)
}

// RunPlan executes a provider's workflow plan.
func RunPlan(ctx context.Context, plan Plan) error {
	return RunGraph(ctx, plan.Graph, plan.Targets)
}

// RunGraph runs graph targets on ctx's session. Interactive runs use a fresh
// session with direct terminal stdio so TUI recipes such as menuconfig work
// even after the progress session has stopped.
func RunGraph(ctx context.Context, graph workflow.Graph, targets []string) error {
	if Interactive(ctx) {
		return runInteractive(ctx, graph, targets)
	}
	if taskgroup.FromContext(ctx) == nil {
		_, err := workflow.Run(ctx, graph, targets)
		return err
	}
	future, err := workflow.Run(ctx, graph, targets)
	if err == nil {
		return future.Wait(ctx)
	}
	return err
}

func runInteractive(ctx context.Context, graph workflow.Graph, targets []string) error {
	rewriteCommands(&graph)
	session, runCtx := taskgroup.New(context.WithoutCancel(ctx), taskgroup.DefaultLimits())
	future, err := workflow.Run(runCtx, graph, targets)
	if err == nil {
		err = future.Wait(runCtx)
	}
	if waitErr := session.Wait(); err == nil {
		err = waitErr
	}
	return err
}

func rewriteCommands(graph *workflow.Graph) {
	for i := range graph.Steps {
		tasks := graph.Steps[i].Tasks
		for j, task := range tasks {
			switch cmd := task.(type) {
			case workflow.Command:
				tasks[j] = interactiveCommand{command: cmd}
			case *workflow.Command:
				tasks[j] = interactiveCommand{command: *cmd}
			case workflow.Thunk:
				tasks[j] = interactiveThunk{thunk: cmd}
			case *workflow.Thunk:
				tasks[j] = interactiveThunk{thunk: *cmd}
			}
		}
	}
}

type interactiveThunk struct {
	thunk workflow.Thunk
}

func (t interactiveThunk) Run(ctx context.Context, _ *taskgroup.Status) error {
	if t.thunk.Eval == nil {
		return nil
	}
	cmds, err := t.thunk.Eval(ctx)
	if err != nil {
		return err
	}
	for _, cmd := range cmds {
		if err := runInteractiveCommand(ctx, cmd); err != nil {
			return err
		}
	}
	return nil
}

type interactiveCommand struct {
	command workflow.Command
}

func (c interactiveCommand) Run(ctx context.Context, _ *taskgroup.Status) error {
	return runInteractiveCommand(ctx, c.command)
}

func runInteractiveCommand(ctx context.Context, command workflow.Command) error {
	if strings.TrimSpace(command.Text) == "" {
		return nil
	}
	cmd := execdriver.MustCommand(ctx, "sh", "-c", command.Text)
	cmd.Dir = command.Dir
	if cmd.Dir == "" {
		cmd.Dir = workflow.Dir(ctx)
	}
	cmd.Env = withInteractive(command.Env)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	err := execdriver.Run(ctx, cmd)
	if err != nil && !command.Ignore {
		return err
	}
	return nil
}

// RunCommand executes name with args in root using direct terminal stdio when
// interactive, or the taskgroup line writer otherwise.
func RunCommand(ctx context.Context, root, name string, args ...string) error {
	return RunCommandEnv(ctx, root, name, nil, args...)
}

// RunCommandEnv is RunCommand with an optional environment overlay. A nil env
// inherits the process environment.
func RunCommandEnv(ctx context.Context, root, name string, env []string, args ...string) error {
	cmd := execdriver.MustCommand(ctx, name, args...)
	cmd.Dir = root
	cmd.Stdin = os.Stdin
	if Interactive(ctx) {
		cmd.Env = withInteractive(env)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return execdriver.Run(ctx, cmd)
	}
	if len(env) > 0 {
		cmd.Env = env
	}
	out := taskgroup.LineWriterFrom(ctx)
	cmd.Stdout = out
	cmd.Stderr = out
	err := execdriver.Run(ctx, cmd)
	if closer, ok := out.(io.Closer); ok {
		_ = closer.Close()
	}
	return err
}

func withInteractive(env []string) []string {
	if len(env) == 0 {
		env = os.Environ()
	}
	out := make([]string, 0, len(env)+2)
	foundCurrent, foundLegacy := false, false
	for _, kv := range env {
		key, _, ok := strings.Cut(kv, "=")
		if ok && key == InteractiveEnv {
			if !foundCurrent {
				out = append(out, InteractiveEnv+"=1")
				foundCurrent = true
			}
			continue
		}
		if ok && key == legacyInteractiveEnv {
			if !foundLegacy {
				out = append(out, legacyInteractiveEnv+"=1")
				foundLegacy = true
			}
			continue
		}
		out = append(out, kv)
	}
	if !foundCurrent {
		out = append(out, InteractiveEnv+"=1")
	}
	if !foundLegacy {
		out = append(out, legacyInteractiveEnv+"=1")
	}
	return out
}
