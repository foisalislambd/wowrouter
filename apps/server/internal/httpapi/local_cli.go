package httpapi

import (
	"context"

	"airoute/server/internal/provider/exec"
)

// withLocalCLI attaches the saved local-CLI policy. A missing store or a
// read error denies every launch.
func (s *Server) withLocalCLI(ctx context.Context) context.Context {
	policy := exec.LocalCLIPolicy{}
	if s.Store != nil {
		if cfg, err := s.Store.SafetySettings(); err == nil {
			policy = exec.LocalCLIPolicy{
				Enabled:      cfg.LocalCLIEnabled,
				Allow:        cfg.LocalCLIAllowBinaries,
				ShellEnabled: cfg.ShellEnabled,
				ShellAllow:   cfg.ShellAllowBinaries,
			}
		}
	}
	return exec.WithLocalCLI(ctx, policy)
}
