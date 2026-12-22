package x

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/lewtec/lewkit/x/errs"
	"github.com/lewtec/lewkit/x/workflow/driver"
)

// Provider runs explicit shell/argv commands.
type Provider struct{}

// ErrCommandRequired is returned when an x string rule has no command.
var ErrCommandRequired = errs.Wrap(errs.ErrRequired, "x rule requires a command after ':'")

func (Provider) Name() string { return "x" }

func (Provider) Build(ctx context.Context, req driver.Request) (driver.Plan, error) {
	step := req.Step
	var task driver.CommandTask
	if len(step.Argv) > 0 {
		task = driver.CommandTask{
			Name: step.Argv[0],
			Args: step.Argv[1:],
			Dir:  req.Root,
		}
	} else {
		command := strings.TrimSpace(step.Arg)
		if command == "" {
			return driver.Plan{}, ErrCommandRequired
		}
		shellPath := step.Shell
		if shellPath == "" {
			shellPath = driver.ResolveShell(ctx)
		}
		task = driver.CommandTask{
			Name: shellPath,
			Args: shellArgs(shellPath, command),
			Dir:  req.Root,
		}
	}
	name := step.String()
	return driver.SingleStep(req.Root, name, name, task), nil
}

func shellArgs(shellPath, command string) []string {
	name := strings.ToLower(filepath.Base(shellPath))
	switch name {
	case "pwsh", "pwsh.exe", "powershell", "powershell.exe":
		return []string{"-Command", command}
	case "cmd", "cmd.exe":
		return []string{"/c", command}
	default:
		return []string{"-c", command}
	}
}

func init() {
	driver.Register(Provider{})
}
