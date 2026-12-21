package rule

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
)

// Provider runs one task step kind.
type Provider interface {
	Name() string
	Run(ctx context.Context, root string, step Step) error
}

var (
	registryMu sync.RWMutex
	registry   = map[string]Provider{}

	ErrUnknownProvider = errors.New("unknown rule provider")
)

// Register adds a provider to the global registry. Provider packages call
// this from init() and are wired in through internal/rule/prelude.
func Register(provider Provider) {
	if provider == nil {
		panic("rule: nil provider")
	}
	name := provider.Name()
	if strings.TrimSpace(name) == "" {
		panic("rule: provider with empty name")
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, exists := registry[name]; exists {
		panic("rule: duplicate provider " + name)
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

// Runner dispatches steps to registered providers.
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

// Run executes one string rule reference.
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

// RunStep executes an already parsed step.
func (r *Runner) RunStep(ctx context.Context, step Step) error {
	provider, ok := r.providers[step.Provider]
	if !ok {
		names := make([]string, 0, len(r.providers))
		for name := range r.providers {
			names = append(names, name)
		}
		sort.Strings(names)
		return fmt.Errorf("%w %q (known: %s)", ErrUnknownProvider, step.Provider, strings.Join(names, ", "))
	}
	slog.Info("run rule", "rule", step.String(), "provider", step.Provider)
	if err := provider.Run(ctx, r.root, step); err != nil {
		return fmt.Errorf("rule %q: %w", step.String(), err)
	}
	return nil
}

// RunAll executes string rule references in order.
func (r *Runner) RunAll(ctx context.Context, rules []string) error {
	for _, raw := range rules {
		if err := r.Run(ctx, raw); err != nil {
			return err
		}
	}
	return nil
}
