package driver

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"

	"github.com/lewtec/lewkit/x/errs"
	"github.com/lewtec/lewkit/x/workflow"
)

// Request carries the root and parsed step for a provider to turn into a workflow.
type Request struct {
	Root string
	Step Step
}

// Plan is the workflow graph a provider builds for one step.
type Plan struct {
	Graph   workflow.Graph
	Targets []string
}

// Provider turns a step reference into a workflow graph.
type Provider interface {
	Name() string
	Build(ctx context.Context, req Request) (Plan, error)
}

var (
	registryMu sync.RWMutex
	registry   = map[string]Provider{}
)

// Register adds a provider to the process-wide registry.
func Register(provider Provider) {
	if provider == nil {
		panic("workflow driver: nil provider")
	}
	name := provider.Name()
	if strings.TrimSpace(name) == "" {
		panic("workflow driver: provider with empty name")
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, exists := registry[name]; exists {
		panic("workflow driver: duplicate provider " + name)
	}
	registry[name] = provider
}

func registeredProviders() map[string]Provider {
	registryMu.RLock()
	defer registryMu.RUnlock()
	out := make(map[string]Provider, len(registry))
	for name, provider := range registry {
		out[name] = provider
	}
	return out
}

var (
	ErrRuleFailed = errs.Wrap(errs.ErrUnavailable, "rule failed")
	ErrNilBuild   = errs.Wrap(errs.ErrInvalid, "workflow driver: nil build function")
)

// Runner dispatches parsed steps to providers.
type Runner struct {
	root      string
	providers map[string]Provider
}

// NewRunner creates a runner anchored at root using the registered providers.
func NewRunner(root string) *Runner {
	return &Runner{
		root:      root,
		providers: registeredProviders(),
	}
}

// Provider returns a registered provider by name.
func (r *Runner) Provider(name string) (Provider, bool) {
	provider, ok := r.providers[name]
	return provider, ok
}

// Run executes one string step reference.
func (r *Runner) Run(ctx context.Context, raw string) error {
	step, err := Parse(raw)
	if err == nil {
		return r.RunStep(ctx, step)
	}
	return err
}

// RunArgv executes an x argv step directly without a shell.
func (r *Runner) RunArgv(ctx context.Context, argv []string) error {
	step, err := stepFromArgv(argv)
	if err == nil {
		return r.RunStep(ctx, step)
	}
	return err
}

// RunStep builds a workflow for step and executes it.
func (r *Runner) RunStep(ctx context.Context, step Step) error {
	provider, ok := r.Provider(step.Provider)
	if !ok {
		names := make([]string, 0, len(r.providers))
		for name := range r.providers {
			names = append(names, name)
		}
		sort.Strings(names)
		return fmt.Errorf("%w %q (known: %s)", ErrUnknownProvider, step.Provider, strings.Join(names, ", "))
	}
	slog.Info("run rule", "rule", step.String(), "provider", step.Provider)
	plan, err := provider.Build(ctx, Request{Root: r.root, Step: step})
	if err == nil {
		err = RunPlan(ctx, plan)
	}
	if err != nil {
		return fmt.Errorf("%w: %q: %w", ErrRuleFailed, step.String(), err)
	}
	return nil
}

// RunAll executes string step references in order.
func (r *Runner) RunAll(ctx context.Context, rules []string) error {
	for _, raw := range rules {
		if err := r.Run(ctx, raw); err != nil {
			return err
		}
	}
	return nil
}

// PlanBuilder adapts a function to a Provider.
type PlanBuilder struct {
	ProviderName string
	BuildFn      func(context.Context, Request) (Plan, error)
}

func (p PlanBuilder) Name() string { return p.ProviderName }
func (p PlanBuilder) Build(ctx context.Context, req Request) (Plan, error) {
	if p.BuildFn == nil {
		return Plan{}, ErrNilBuild
	}
	return p.BuildFn(ctx, req)
}
