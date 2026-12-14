package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"airoute/server/internal/httpapi"
	"airoute/server/internal/remote"
	"airoute/server/internal/secret"
	"airoute/server/internal/store"
)

type Options struct {
	Addr    string
	DataDir string
	WebDir  string
	OnReady func()
	// AllowRemote permits a non-loopback Addr. It only takes effect when a
	// panel password (or OIDC) is set and at least one router API key
	// exists; otherwise startup is refused. WOWROUTER_ALLOW_REMOTE=1 is
	// the environment equivalent.
	AllowRemote bool
}

func Run(ctx context.Context, opt Options) error {
	if opt.Addr == "" {
		opt.Addr = "127.0.0.1:8787"
	}
	if opt.DataDir == "" {
		dir, err := DefaultDataDir()
		if err != nil {
			return err
		}
		opt.DataDir = dir
	}
	allowRemote := opt.AllowRemote || os.Getenv("WOWROUTER_ALLOW_REMOTE") == "1"
	if err := validateListenAddr(opt.Addr, allowRemote); err != nil {
		return err
	}
	if err := os.MkdirAll(opt.DataDir, 0o700); err != nil {
		return err
	}
	// A staged backup restore swaps the database file before it is opened.
	// On failure the original database is kept and the pending files stay
	// in place; see store.ApplyPendingRestore.
	if applied, err := store.ApplyPendingRestore(opt.DataDir); err != nil {
		log.Printf("backup restore: %v", err)
	} else if applied {
		log.Printf("backup restore applied; previous database kept as airoute.db.pre-restore-* in %s", opt.DataDir)
	}
	key, err := secret.LoadKey(opt.DataDir)
	if err != nil {
		return err
	}
	db, err := store.Open(filepath.Join(opt.DataDir, "airoute.db"), key)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := checkRemoteBind(opt.Addr, allowRemote, db); err != nil {
		return err
	}
	if kind, _ := remote.ClassifyAddr(opt.Addr); kind != remote.BindLoopback && !inDocker() {
		log.Printf("WARNING: listening on %s (%s). Anyone who can reach this address gets the panel sign-in and the API; keep the panel password on and use router API keys.", opt.Addr, kind)
	}

	webDir := FindWebDir(opt.WebDir)
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	api := httpapi.New(db, webDir, opt.Addr, opt.DataDir)
	api.Stop = stop
	server := &http.Server{
		Addr:              opt.Addr,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    1 << 20,
		BaseContext: func(_ net.Listener) context.Context {
			return runCtx
		},
	}

	listener, err := net.Listen("tcp", opt.Addr)
	if err != nil {
		return err
	}
	log.Printf("WowRouter listening on http://%s", opt.Addr)
	log.Printf("data directory: %s", opt.DataDir)
	if webDir == "" {
		log.Printf("panel build not found; API is up, UI will come from the Vite dev server")
	} else {
		log.Printf("serving panel from %s", webDir)
	}
	errCh := make(chan error, 1)
	go func() {
		err := server.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		errCh <- err
	}()
	if opt.OnReady != nil {
		opt.OnReady()
	}
	// systemd Type=notify: the listener is up and serving. Both calls
	// are no-ops outside systemd (no $NOTIFY_SOCKET).
	_ = sdNotify("READY=1")
	startWatchdog(runCtx)

	select {
	case <-runCtx.Done():
		_ = sdNotify("STOPPING=1")
		if err := api.CloseTunnels(); err != nil {
			log.Printf("tunnel shutdown: %v", err)
		}
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			// Hijacked (WebSocket) connections are not waited on by
			// Shutdown; force-close so handlers stop using the store
			// before the deferred db.Close runs.
			_ = server.Close()
		}
		<-errCh
		return nil
	case err := <-errCh:
		if err := api.CloseTunnels(); err != nil {
			log.Printf("tunnel shutdown: %v", err)
		}
		return err
	}
}

func inDocker() bool {
	return os.Getenv("WOWROUTER_IN_DOCKER") == "1" || os.Getenv("AIROUTE_IN_DOCKER") == "1"
}

// validateListenAddr is the pre-database gate: loopback always passes,
// Docker all-interfaces passes (the container boundary protects it), and
// anything else needs the explicit remote opt-in. The password/key
// requirements are checked by checkRemoteBind once the store is open.
func validateListenAddr(addr string, allowRemote bool) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("listen address: %w", err)
	}
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	if inDocker() && (host == "0.0.0.0" || host == "::") {
		return nil
	}
	ip := net.ParseIP(host)
	if ip != nil && ip.IsLoopback() {
		return nil
	}
	if allowRemote {
		return nil
	}
	return errors.New("listen address must stay on this computer; to expose it on your network, restart with -allow-remote (or WOWROUTER_ALLOW_REMOTE=1) after setting a panel password and creating a router API key")
}

// checkRemoteBind enforces password + API key for non-loopback binds.
// Docker all-interfaces is exempt: publishing the port is the operator's
// explicit choice and the docs require a password there.
func checkRemoteBind(addr string, allowRemote bool, db *store.Store) error {
	kind, err := remote.ClassifyAddr(addr)
	if err != nil {
		return err
	}
	if kind == remote.BindLoopback || (inDocker() && kind == remote.BindAll) {
		return nil
	}
	locked, err := db.PanelLocked()
	if err != nil {
		return err
	}
	keys, err := db.ListRouterKeys()
	if err != nil {
		return err
	}
	return remote.CheckRemoteBind(addr, allowRemote, locked, len(keys))
}

func DefaultDataDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "airoute-router"), nil
}

func FindWebDir(explicit string) string {
	exeDir := ""
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	return pickWebDir(webDirCandidates(explicit, exeDir))
}

func webDirCandidates(explicit, exeDir string) []string {
	var candidates []string
	if explicit != "" {
		candidates = append(candidates, explicit)
	}
	if exeDir != "" {
		candidates = append(candidates, filepath.Join(exeDir, "panel"))
	}
	return append(candidates, filepath.Join("apps", "panel", "dist"), "dist")
}

func pickWebDir(candidates []string) string {
	for _, candidate := range candidates {
		info, err := os.Stat(filepath.Join(candidate, "index.html"))
		if err == nil && !info.IsDir() {
			abs, err := filepath.Abs(candidate)
			if err == nil {
				return abs
			}
			return candidate
		}
	}
	return ""
}

func WaitHealthy(addr string) error {
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if Probe(addr) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("WowRouter did not start on %s", addr)
}
