package ninja

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/lewtec/modot/internal/rule"
	"github.com/lewtec/modot/internal/workflowrun"
)

// Provider runs ninja targets through the lewkit workflow graph.
type Provider struct{}

func (Provider) Name() string { return "ninja" }

func (Provider) Run(ctx context.Context, root string, step rule.Step) error {
	targets := strings.Fields(strings.TrimSpace(step.Arg))
	file := filepath.Join(root, "build.ninja")
	return workflowrun.Ninja(ctx, file, root, targets)
}

func init() {
	rule.Register(Provider{})
}
