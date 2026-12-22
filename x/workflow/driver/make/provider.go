package make

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/lewtec/lewkit/x/workflow/driver"
	makefile "github.com/lewtec/lewkit/x/workflow/make"
)

// Provider builds workflow graphs from Makefiles.
type Provider struct{}

func (Provider) Name() string { return "make" }

func (Provider) Build(ctx context.Context, req driver.Request) (driver.Plan, error) {
	args := strings.Fields(strings.TrimSpace(req.Step.Arg))
	assigns, targets := makefile.ParseArgs(args)
	file := filepath.Join(req.Root, "Makefile")
	return driver.MakePlan(ctx, file, req.Root, assigns, targets)
}

func init() {
	driver.Register(Provider{})
}
