package main

import (
	"context"
	"path/filepath"

	"github.com/lewtec/lewkit/x/cmd"
	"github.com/lewtec/lewkit/x/entry"
	"github.com/lewtec/lewkit/x/taskgroup/progress"
	"github.com/lewtec/lewkit/x/workflow/driver"
	_ "github.com/lewtec/lewkit/x/workflow/driver/prelude"
)

type workflowRunCmd struct {
	Interactive cmd.Flag        `long:"interactive" help:"Run steps with real terminal stdio for TUI commands"`
	Dir         cmd.WorkDirArg  `short:"C" long:"directory" help:"Directory to run providers in"`
	steps       []cmd.StringArg `help:"rule steps (make:target, ninja:target, mise:task, taskfile:task, x:command)"`
}

func (workflowRunCmd) Description() string {
	return "run provider workflow steps"
}

func (c *workflowRunCmd) Run(ctx context.Context) error {
	raws := cmd.Values(c.steps)
	if len(raws) == 0 {
		return cmd.ErrUsage
	}
	root, err := filepath.Abs(c.Dir.Value())
	if err != nil {
		return err
	}
	runner := driver.NewRunner(root)
	// A single root step owns the terminal: defer it until the progress view
	// is gone so TUI recipes such as menuconfig keep the real terminal.
	passthrough := c.Interactive.Value() || (len(raws) == 1 && progress.Interactive())
	if passthrough {
		return entry.RunAfterView(ctx, func(after context.Context) error {
			ictx := driver.WithInteractive(context.WithoutCancel(after))
			return runner.RunAll(ictx, raws)
		})
	}
	return runner.RunAll(ctx, raws)
}
