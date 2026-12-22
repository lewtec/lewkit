package taskfile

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

var (
	// ErrTaskNotFound is returned when a Taskfile has no such task or alias.
	ErrTaskNotFound = errs.Wrap(errs.ErrNotFound, "taskfile task not found")
	ErrListTasks    = errs.Wrap(errs.ErrUnavailable, "task --list-all --json")
	ErrParseTasks   = errs.Wrap(errs.ErrInvalid, "parse task --list-all --json")
)

type taskCache struct {
	mu     sync.Mutex
	byRoot map[string]map[string]bool
}

// Provider turns go-task tasks into single-step workflow graphs.
type Provider struct {
	name  string
	cache *taskCache
}

func newProvider(name string, cache *taskCache) *Provider {
	return &Provider{name: name, cache: cache}
}

func (p *Provider) Name() string { return p.name }

func (p *Provider) Build(ctx context.Context, req driver.Request) (driver.Plan, error) {
	task := strings.TrimSpace(req.Step.Arg)
	taskBin, err := driver.ResolveTool(ctx, req.Root, "taskfile", "task")
	if err != nil {
		return driver.Plan{}, err
	}
	name := req.Step.String()
	if task == "" {
		return driver.SingleStep(req.Root, name, name, driver.CommandTask{
			Name: taskBin,
			Dir:  req.Root,
		}), nil
	}
	tasks, err := p.loadTasks(ctx, req.Root, taskBin)
	if err != nil {
		return driver.Plan{}, err
	}
	if !tasks[task] {
		names := make([]string, 0, len(tasks))
		for taskName := range tasks {
			names = append(names, taskName)
		}
		sort.Strings(names)
		return driver.Plan{}, fmt.Errorf("%w: %q (available: %s)", ErrTaskNotFound, task, strings.Join(names, ", "))
	}
	return driver.SingleStep(req.Root, name, name, driver.CommandTask{
		Name: taskBin,
		Args: []string{task},
		Dir:  req.Root,
	}), nil
}

func (p *Provider) loadTasks(ctx context.Context, root, taskBin string) (map[string]bool, error) {
	p.cache.mu.Lock()
	if cached, ok := p.cache.byRoot[root]; ok {
		p.cache.mu.Unlock()
		return cached, nil
	}
	p.cache.mu.Unlock()

	cmd := execdriver.MustCommand(ctx, taskBin, "--list-all", "--json")
	cmd.Dir = root
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := execdriver.Run(ctx, cmd); err != nil {
		return nil, fmt.Errorf("%w: %w: %s", ErrListTasks, err, strings.TrimSpace(stderr.String()))
	}
	var listing struct {
		Tasks []struct {
			Name    string   `json:"name"`
			Aliases []string `json:"aliases"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &listing); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrParseTasks, err)
	}
	tasks := make(map[string]bool, len(listing.Tasks))
	for _, entry := range listing.Tasks {
		if entry.Name != "" {
			tasks[entry.Name] = true
		}
		for _, alias := range entry.Aliases {
			if alias != "" {
				tasks[alias] = true
			}
		}
	}
	p.cache.mu.Lock()
	if p.cache.byRoot == nil {
		p.cache.byRoot = map[string]map[string]bool{}
	}
	p.cache.byRoot[root] = tasks
	p.cache.mu.Unlock()
	return tasks, nil
}

func init() {
	cache := &taskCache{}
	driver.Register(newProvider("taskfile", cache))
	driver.Register(newProvider("task", cache))
}
