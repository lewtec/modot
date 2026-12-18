package ci

import (
	"context"

	pkg_ci "github.com/lewtec/modot/internal/ci"
)

type Command struct{}

func (Command) Description() string {
	return "Run the standard CI flow through mise tasks (modot format/lint fallback)"
}

func (Command) Run(ctx context.Context) error {
	return pkg_ci.Run(ctx, "")
}
