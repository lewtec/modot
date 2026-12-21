package make

import (
	"context"
	"strings"

	"github.com/lewtec/modot/internal/rule"
)

// Provider runs make targets.
type Provider struct{}

func (Provider) Name() string { return "make" }

func (Provider) Run(ctx context.Context, root string, step rule.Step) error {
	args := []string{}
	if target := strings.TrimSpace(step.Arg); target != "" {
		args = append(args, target)
	}
	return rule.RunCommand(ctx, root, "make", args...)
}

func init() {
	rule.Register(Provider{})
}
