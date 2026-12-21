package ci

import (
	"context"

	pkg_ci "github.com/lewtec/modot/internal/ci"
)

type Command struct{}

func (Command) Description() string {
	return "Run ordered rule steps from ci.steps in modot.cue"
}

func (Command) Run(ctx context.Context) error {
	return pkg_ci.Run(ctx, "")
}
