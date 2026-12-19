package pkg

import (
	"github.com/lewtec/lewkit/x/tool/registry"
)

func init() {
	registry.RegisterTool("antigravity-cli", newAntigravityCLI)
}
