package make

import (
	"context"
	"path/filepath"
	"strings"

	makefile "github.com/lewtec/lewkit/x/workflow/make"
	"github.com/lewtec/modot/internal/rule"
	"github.com/lewtec/modot/internal/workflowrun"
)

// Provider runs make targets through the lewkit workflow graph.
type Provider struct{}

func (Provider) Name() string { return "make" }

func (Provider) Run(ctx context.Context, root string, step rule.Step) error {
	args := strings.Fields(strings.TrimSpace(step.Arg))
	assigns, targets := makefile.ParseArgs(args)
	file := filepath.Join(root, "Makefile")
	return workflowrun.Make(ctx, file, root, assigns, targets)
}

func init() {
	rule.Register(Provider{})
}
