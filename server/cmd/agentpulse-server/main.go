package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/agentpulse/server/internal/api"
	"github.com/agentpulse/server/internal/auth"
	"github.com/agentpulse/server/internal/sse"
	"github.com/agentpulse/server/internal/store"
)

func envOrDefault(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func main() {
	addr := flag.String("addr", envOrDefault("AGENTPULSE_ADDR", ":8080"), "HTTP listen address")
	dataDir := flag.String("data-dir", envOrDefault("AGENTPULSE_DATA_DIR", "./data"), "Persistent data directory for SQLite, blobs, keys, and backups")
	adminUser := flag.String("admin-username", envOrDefault("AGENTPULSE_ADMIN_USERNAME", "admin"), "Initial admin username when bootstrapping")
	adminPass := flag.String("admin-password", os.Getenv("AGENTPULSE_ADMIN_PASSWORD"), "Optional initial admin password for automatic first-boot setup")
	flag.Parse()

	st, err := store.Open(*dataDir)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer st.Close()

	jwtSecret, err := auth.LoadOrCreateKey(filepath.Join(st.DataDir(), "jwt.key"), os.Getenv("AGENTPULSE_JWT_SECRET"))
	if err != nil {
		log.Fatalf("load jwt secret: %v", err)
	}
	// Persist/load master key for Phase 3 LLM API key & Phase 5 Webhook secret AES-256-GCM encryption.
	masterKey, err := auth.LoadOrCreateKey(filepath.Join(st.DataDir(), "master.key"), os.Getenv("AGENTPULSE_MASTER_KEY"))
	if err != nil {
		log.Fatalf("load master key: %v", err)
	}

	// Optional automatic admin bootstrap when AGENTPULSE_ADMIN_PASSWORD is supplied and no user exists.
	if strings.TrimSpace(*adminPass) != "" {
		hasUsers, err := st.HasUsers(context.Background())
		if err != nil {
			log.Fatalf("check users: %v", err)
		}
		if !hasUsers {
			hash, err := auth.HashPassword(*adminPass)
			if err != nil {
				log.Fatalf("hash bootstrap admin password: %v", err)
			}
			u, err := st.CreateInitialAdmin(context.Background(), *adminUser, hash)
			if err != nil && !errors.Is(err, store.ErrAlreadyInitialized) {
				log.Fatalf("bootstrap admin user: %v", err)
			}
			if u != nil {
				log.Printf("bootstrapped initial admin user %q (id=%s)", u.Username, u.ID)
			}
		}
	}

	authMgr := auth.NewManager(jwtSecret, auth.DefaultAccessTTL, auth.DefaultRefreshTTL)
	broker := sse.NewBroker()
	defer broker.Close()

	apiServer := api.NewServer(st, authMgr, broker, api.WithMasterKey(masterKey))
	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           apiServer.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	// Periodic milestone due/overdue notification checker & optional LLM session fallback summarizer.
	bgCtx, bgCancel := context.WithCancel(context.Background())
	defer bgCancel()
	go func() {
		_ = st.CheckMilestoneNotifications(bgCtx)
		if apiServer.LLM() != nil {
			_, _ = apiServer.LLM().RunFallbackSummaryPass(bgCtx)
		}
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-bgCtx.Done():
				return
			case <-ticker.C:
				_ = st.CheckMilestoneNotifications(bgCtx)
				if apiServer.LLM() != nil {
					_, _ = apiServer.LLM().RunFallbackSummaryPass(bgCtx)
				}
			}
		}
	}()

	errCh := make(chan error, 1)
	go func() {
		log.Printf("AgentPulse server listening on %s (data-dir=%s)", *addr, st.DataDir())
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-sigCh:
		log.Printf("received signal %s, shutting down gracefully...", sig)
	case err := <-errCh:
		if err != nil {
			log.Fatalf("http server error: %v", err)
		}
		return
	}

	bgCancel()
	broker.Close()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		log.Printf("graceful shutdown error: %v", err)
	}
	log.Printf("AgentPulse server stopped cleanly.")
}
