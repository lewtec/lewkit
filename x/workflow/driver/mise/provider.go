package mise

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"

	execdriver "github.com/lewtec/lewkit/x/driver/exec"
	"github.com/lewtec/lewkit/x/errs"
	"github.com/lewtec/lewkit/x/workflow/driver"
)

// Provider turns mise tasks into single-step workflow graphs.
type Provider struct {
	mu    sync.Mutex
	tasks map[string]map[string]bool
}

var (
	ErrTaskRequired = errs.Wrap(errs.ErrRequired, "mise rule requires a task after ':'")
	ErrTaskNotFound = errs.Wrap(errs.ErrNotFound, "mise task not found")
	ErrMiseTasks    = errs.Wrap(errs.ErrUnavailable, "mise tasks ls")
	ErrMiseParse    = errs.Wrap(errs.ErrInvalid, "parse mise tasks")
)

func (*Provider) Name() string { return "mise" }

func (p *Provider) Build(ctx context.Context, req driver.Request) (driver.Plan, error) {
	task := strings.TrimSpace(req.Step.Arg)
	if task == "" {
		return driver.Plan{}, ErrTaskRequired
	}
	mise, err := p.binary(ctx, req.Root)
	if err != nil {
		return driver.Plan{}, err
	}
	tasks, err := p.loadTasks(ctx, req.Root, mise)
	if err != nil {
		return driver.Plan{}, err
	}
	if !tasks[task] {
		names := make([]string, 0, len(tasks))
		for name := range tasks {
			names = append(names, name)
		}
		sort.Strings(names)
		return driver.Plan{}, fmt.Errorf("%w: %q (available: %s)", ErrTaskNotFound, task, strings.Join(names, ", "))
	}
	name := req.Step.String()
	return driver.SingleStep(req.Root, name, name, driver.CommandTask{
		Name: mise,
		Args: []string{"run", task},
		Dir:  req.Root,
	}), nil
}

func (*Provider) binary(ctx context.Context, root string) (string, error) {
	return driver.ResolveTool(ctx, root, "mise", "mise")
}

func (p *Provider) loadTasks(ctx context.Context, root, mise string) (map[string]bool, error) {
	p.mu.Lock()
	if cached, ok := p.tasks[root]; ok {
		p.mu.Unlock()
		return cached, nil
	}
	p.mu.Unlock()

	cmd := execdriver.MustCommand(ctx, mise, "tasks", "ls", "--json")
	cmd.Dir = root
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := execdriver.Run(ctx, cmd); err != nil {
		return nil, fmt.Errorf("%w: %w: %s", ErrMiseTasks, err, strings.TrimSpace(stderr.String()))
	}
	var entries []struct {
		Name    string   `json:"name"`
		Aliases []string `json:"aliases"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &entries); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrMiseParse, err)
	}
	tasks := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if entry.Name != "" {
			tasks[entry.Name] = true
		}
		for _, alias := range entry.Aliases {
			if alias != "" {
				tasks[alias] = true
			}
		}
	}
	p.mu.Lock()
	if p.tasks == nil {
		p.tasks = map[string]map[string]bool{}
	}
	p.tasks[root] = tasks
	p.mu.Unlock()
	return tasks, nil
}

func init() {
	driver.Register(&Provider{})
}
