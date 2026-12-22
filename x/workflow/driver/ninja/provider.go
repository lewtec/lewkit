package ninja

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/lewtec/lewkit/x/workflow/driver"
)

// Provider builds workflow graphs from Ninja files.
type Provider struct{}

func (Provider) Name() string { return "ninja" }

func (Provider) Build(ctx context.Context, req driver.Request) (driver.Plan, error) {
	targets := strings.Fields(strings.TrimSpace(req.Step.Arg))
	file := filepath.Join(req.Root, "build.ninja")
	return driver.NinjaPlan(ctx, file, req.Root, targets)
}

func init() {
	driver.Register(Provider{})
}
