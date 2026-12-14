package exec

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
)

// LocalCLIPolicy is the explicit opt-in for local CLI executors
// (Auggie, Codex app-server, Devin CLI, ZCode). Enabled is off unless
// Settings says otherwise. Allow is absolute paths. A binary also passes
// when ShellEnabled is on and the path is on ShellAllow, which is the
// shell gate's allow-list.
type LocalCLIPolicy struct {
	Enabled      bool
	Allow        []string
	ShellEnabled bool
	ShellAllow   []string
}

type localCLIKey struct{}

// WithLocalCLI attaches the policy to ctx. The HTTP layer sets this on
// every executor chat. A missing policy refuses the launch.
func WithLocalCLI(ctx context.Context, policy LocalCLIPolicy) context.Context {
	return context.WithValue(ctx, localCLIKey{}, policy)
}

// PermitLocalCLI reports whether this request may spawn bin.
func PermitLocalCLI(ctx context.Context, bin string) error {
	policy, ok := ctx.Value(localCLIKey{}).(LocalCLIPolicy)
	if !ok || !policy.Enabled {
		return fmt.Errorf("local CLI executors are off. Enable them in Settings and allow-list %s before a chat request can launch it", bin)
	}
	if localCLIAllowed(policy.Allow, bin) || (policy.ShellEnabled && localCLIAllowed(policy.ShellAllow, bin)) {
		return nil
	}
	return fmt.Errorf("local CLI %s is not on the allow-list. Add its absolute path under local CLI executors, or turn on shell launch and allow-list it there", bin)
}

func localCLIAllowed(allow []string, bin string) bool {
	if !filepath.IsAbs(bin) {
		return false
	}
	bin = filepath.Clean(bin)
	for _, entry := range allow {
		if filepath.Clean(strings.TrimSpace(entry)) == bin {
			return true
		}
	}
	return false
}
