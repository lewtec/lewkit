package main

import (
	"context"

	"github.com/lewtec/lewkit/x/cmd"
	"github.com/lewtec/lewkit/x/entry"
	"github.com/lewtec/lewkit/x/taskgroup"
	"github.com/lewtec/lewkit/x/taskgroup/progress"
	"github.com/lewtec/lewkit/x/workflow"
	"github.com/lewtec/lewkit/x/workflow/driver"
	makefile "github.com/lewtec/lewkit/x/workflow/make"
	"github.com/lewtec/lewkit/x/workflow/ninja"
)

type workflowCmd struct {
	make  *workflowMakeCmd
	ninja *workflowNinjaCmd
}

func (workflowCmd) Description() string {
	return "run a build graph from a makefile or a ninja file"
}

type workflowMakeCmd struct {
	file    cmd.StringArg   `short:"f" long:"file" default:"Makefile" help:"makefile to read"`
	dir     cmd.WorkDirArg  `short:"C" long:"directory" help:"directory recipes run in"`
	noPrint cmd.Flag        `long:"no-print-directory" help:"accepted and ignored"`
	rest    []cmd.StringArg `help:"targets, or NAME=value"`
}

func (workflowMakeCmd) Description() string {
	return "build targets from a makefile"
}

func (c *workflowMakeCmd) Run(ctx context.Context) error {
	assigns, targets := makefile.ParseArgs(cmd.Values(c.rest))
	file := workflow.Join(c.dir.Value(), c.file.Value())
	dir := c.dir.Value()
	if driver.Interactive(ctx) {
		return entry.RunAfterView(ctx, func(after context.Context) error {
			ictx := driver.WithInteractive(context.WithoutCancel(after))
			return driver.RunMake(ictx, file, dir, assigns, targets)
		})
	}
	return onSession(ctx, "make", targets, func(ctx context.Context, st *taskgroup.Status) (workflow.Graph, error) {
		st.Update(file)
		parsed, err := makefile.Load(ctx, file, dir, assigns, targets)
		if err != nil {
			return workflow.Graph{}, err
		}
		return parsed.Graph(ctx, targets)
	})
}

// onSession reads the file as a task so the progress view opens during load.
// Recipe steps are children of that task. This task is CPU, so it schedules
// the graph and returns the future unwaited. Waiting here would hold a pool
// worker until the steps finished. The session wait is the barrier.
// entry.Run already shows this session, so progress.Run joins that view and
// does not start another. With no session yet, Run waits and returns that error.
func onSession(ctx context.Context, name string, targets []string, load func(context.Context, *taskgroup.Status) (workflow.Graph, error)) error {
	session, ctx := sessionFrom(ctx)
	return progress.Run(session, ctx, func(ctx context.Context) error {
		taskgroup.Go(ctx, name, taskgroup.CPU, func(ctx context.Context, st *taskgroup.Status) error {
			graph, err := load(ctx, st)
			if err != nil {
				return err
			}
			_, err = workflow.Run(ctx, graph, targets)
			return err
		})
		return nil
	})
}

type workflowNinjaCmd struct {
	file cmd.StringArg   `short:"f" long:"file" default:"build.ninja" help:"ninja file to read"`
	dir  cmd.WorkDirArg  `short:"C" long:"directory" help:"directory commands run in"`
	rest []cmd.StringArg `help:"targets"`
}

func (workflowNinjaCmd) Description() string {
	return "build targets from a ninja file"
}

func (c *workflowNinjaCmd) Run(ctx context.Context) error {
	targets := cmd.Values(c.rest)
	file := workflow.Join(c.dir.Value(), c.file.Value())
	dir := c.dir.Value()
	if driver.Interactive(ctx) {
		return entry.RunAfterView(ctx, func(after context.Context) error {
			ictx := driver.WithInteractive(context.WithoutCancel(after))
			return driver.RunNinja(ictx, file, dir, targets)
		})
	}
	return onSession(ctx, "ninja", targets, func(ctx context.Context, st *taskgroup.Status) (workflow.Graph, error) {
		st.Update(file)
		parsed, err := ninja.Load(ctx, file, dir)
		if err != nil {
			return workflow.Graph{}, err
		}
		return parsed.Graph(targets)
	})
}
