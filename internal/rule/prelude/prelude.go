// Package prelude registers the workflow drivers and modot-specific hooks.
package prelude

import (
	"context"

	lewdriver "github.com/lewtec/lewkit/x/workflow/driver"
	_ "github.com/lewtec/lewkit/x/workflow/driver/prelude"
	"github.com/lewtec/modot/internal/driver/shell"
	_ "github.com/lewtec/modot/internal/rule/provider/modot"
	"github.com/lewtec/modot/internal/tool"
)

func init() {
	lewdriver.SetToolResolver(func(ctx context.Context, root, name, binary string) (string, error) {
		return tool.ResolveLazyToolAt(ctx, root, name, binary)
	})
	lewdriver.SetShellResolver(func(ctx context.Context) (string, error) {
		return shell.Path(ctx)
	})
}
