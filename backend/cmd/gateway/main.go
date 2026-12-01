package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/admin"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/admission"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/auth"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/config"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/ledger"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/relay"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/server"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/store"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/telemetry"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/webui"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "gateway error: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	configPath := flag.String("config", os.Getenv("GATEWAY_CONFIG_FILE"), "optional YAML config file path")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	startupCtx, startupCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer startupCancel()

	pgPool, err := store.NewPostgresPool(startupCtx, cfg.Postgres)
	if err != nil {
		return fmt.Errorf("connect postgres (fail-fast): %w", err)
	}
	defer pgPool.Close()

	cipher, err := store.NewChannelKeyCipher(cfg.Security.MasterKeyBytes)
	if err != nil {
		return fmt.Errorf("init channel cipher: %w", err)
	}

	snapStore, err := store.NewSnapshotStore(pgPool, cipher)
	if err != nil {
		return fmt.Errorf("init snapshot store: %w", err)
	}
	if _, err := snapStore.Reload(startupCtx); err != nil {
		return fmt.Errorf("initial routing snapshot load (fail-fast): %w", err)
	}

	redisClient := redis.NewClient(&redis.Options{
		Addr:     cfg.Redis.Addr,
		Password: cfg.Redis.Password,
		DB:       cfg.Redis.DB,
	})
	defer func() { _ = redisClient.Close() }()

	if err := redisClient.Ping(startupCtx).Err(); err != nil {
		logger.Warn("redis unreachable at startup; /readyz will report 503 until connected",
			slog.String("addr", cfg.Redis.Addr),
			slog.String("error", err.Error()),
		)
	}

	authenticator, err := auth.NewSnapshotAuthenticator(snapStore)
	if err != nil {
		return fmt.Errorf("init authenticator: %w", err)
	}

	admissionCtrl, err := admission.NewController(redisClient, cfg.Admission, logger)
	if err != nil {
		return fmt.Errorf("init admission controller: %w", err)
	}

	ledgerWorker, err := ledger.NewWorker(pgPool, cfg.Ledger, logger)
	if err != nil {
		return fmt.Errorf("init ledger worker: %w", err)
	}
	ledgerWorker.Start()
	var ledgerDrained bool
	defer func() {
		if !ledgerDrained {
			abortCtx, abortCancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout)
			defer abortCancel()
			_ = ledgerWorker.Shutdown(abortCtx)
		}
	}()

	relaySvc, err := relay.NewService(
		&snapshotRouteResolver{snapshots: snapStore},
		&admissionAdapter{ctrl: admissionCtrl},
		ledgerWorker,
		cfg.Relay,
		cfg.Server,
		cfg.Admission,
		server.DrainChanFromContext,
	)
	if err != nil {
		return fmt.Errorf("init relay service: %w", err)
	}

	telemetryProvider, err := telemetry.NewProvider(cfg.Telemetry, telemetry.CollectorSources{
		AdmissionStats: func() telemetry.AdmissionStats {
			st := admissionCtrl.Stats()
			return telemetry.AdmissionStats{
				AllowedTotal:         st.AllowedTotal,
				RejectedQuotaTotal:   st.RejectedQuotaTotal,
				RejectedRateTotal:    st.RejectedRateTotal,
				Rejected400Total:     st.Rejected400Total,
				DegradedLocalTotal:   st.DegradedLocalTotal,
				RedisLeaseSweptTotal: st.RedisLeaseSweptTotal,
			}
		},
		LedgerStats: func() telemetry.LedgerStats {
			st := ledgerWorker.Stats()
			return telemetry.LedgerStats{
				DroppedTotal: st.DroppedTotal,
				QueueDepth:   st.QueueDepth,
			}
		},
		CircuitStates: func() []telemetry.CircuitStateValue {
			return collectChannelCircuitStates(snapStore, relaySvc.CircuitSnapshots())
		},
	})
	if err != nil {
		return fmt.Errorf("init telemetry provider: %w", err)
	}
	defer func() {
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer shutCancel()
		_ = telemetryProvider.Shutdown(shutCtx)
	}()
	relaySvc.SetTelemetry(telemetryProvider)

	adminRepo, err := store.NewAdminRepository(pgPool, cipher)
	if err != nil {
		return fmt.Errorf("init admin repository: %w", err)
	}
	if err := bootstrapAdminUser(startupCtx, adminRepo, cfg.Security, logger); err != nil {
		return fmt.Errorf("bootstrap admin user: %w", err)
	}

	adminSessions, err := auth.NewAdminSessionManager(cfg.Security.JWTSecret, cfg.Security.JWTTTL)
	if err != nil {
		return fmt.Errorf("init admin session manager: %w", err)
	}
	configSyncer := &clusterConfigSyncer{
		snapshots: snapStore,
		rdb:       redisClient,
		relay:     relaySvc,
		logger:    logger,
	}
	adminHandler, err := admin.NewHandler(adminRepo, adminSessions, configSyncer, relaySvc)
	if err != nil {
		return fmt.Errorf("init admin handler: %w", err)
	}

	drain := server.NewDrainCoordinator()
	engine, err := server.NewEngine(server.RouterDeps{
		Logger:          logger,
		ServerConfig:    cfg.Server,
		TelemetryConfig: cfg.Telemetry,
		Drain:           drain,
		PostgresPing:    pgPool.Ping,
		RedisPing:       func(ctx context.Context) error { return redisClient.Ping(ctx).Err() },
		Authenticator:   authenticator,
		Relay:           relaySvc,
		AdminSession:    adminSessions,
		AdminHandler:    adminHandler,
		MetricsHandler:  telemetryProvider.MetricsHandler(),
		HTTPMetrics:     telemetryProvider.RecordHTTPRequest,
		WebUIHandler:    webui.Handler(),
	})
	if err != nil {
		return fmt.Errorf("init router engine: %w", err)
	}

	refreshCtx, refreshCancel := context.WithCancel(context.Background())
	var refreshWg sync.WaitGroup
	refreshWg.Add(2)
	go func() {
		defer refreshWg.Done()
		snapStore.StartRefreshLoop(refreshCtx, cfg.Relay.SnapshotRefreshInterval, logger)
	}()
	go func() {
		defer refreshWg.Done()
		snapStore.StartPubSubLoop(refreshCtx, redisClient, relaySvc.ResetCircuit, logger)
	}()
	defer func() {
		refreshCancel()
		refreshWg.Wait()
	}()

	srv := &http.Server{
		Addr:              cfg.Server.ListenAddr,
		Handler:           engine,
		ReadHeaderTimeout: cfg.Server.ReadHeaderTimeout,
		IdleTimeout:       cfg.Server.IdleTimeout,
		// Never set a short global WriteTimeout; long SSE streams clear write deadlines via ResponseController.
		BaseContext: func(net.Listener) context.Context {
			return server.WithDrainChan(context.Background(), drain.Chan())
		},
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("gateway listening", slog.String("addr", cfg.Server.ListenAddr))
		errCh <- srv.ListenAndServe()
	}()

	sigCtx, stopSig := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stopSig()

	select {
	case serveErr := <-errCh:
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			return fmt.Errorf("http server error: %w", serveErr)
		}
		return nil
	case <-sigCtx.Done():
		logger.Info("shutdown signal received; starting staged drain")
	}

	// Stage 1 & 2: flip /readyz to 503 and wait for load balancer endpoint removal.
	drain.MarkDraining()
	if cfg.Server.DrainWait > 0 {
		time.Sleep(cfg.Server.DrainWait)
	}

	// Stage 3: broadcast drain signal solely to in-flight SSE handlers.
	drain.Close()

	// Stage 4: drain active HTTP handlers gracefully within ShutdownTimeout.
	shutCtx, shutCancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout)
	defer shutCancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		logger.Warn("http server shutdown finished with error", slog.String("error", err.Error()))
	}

	serveErr := <-errCh
	if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		return fmt.Errorf("http server exit error: %w", serveErr)
	}

	// Stage 5: stop background loops, close(ledgerCh) + ledgerWg.Wait() before deferred pool closes.
	refreshCancel()
	refreshWg.Wait()

	flushCtx, flushCancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout)
	defer flushCancel()
	if err := ledgerWorker.Shutdown(flushCtx); err != nil {
		logger.Warn("ledger shutdown finished with error", slog.String("error", err.Error()))
	}
	ledgerDrained = true

	logger.Info("gateway shutdown complete")
	return nil
}

func bootstrapAdminUser(
	ctx context.Context,
	repo *store.AdminRepository,
	sec config.SecurityConfig,
	logger *slog.Logger,
) error {
	if strings.TrimSpace(sec.AdminPassword) != "" {
		hash, err := auth.HashPassword(sec.AdminPassword)
		if err != nil {
			return err
		}
		created, err := repo.EnsureBootstrapAdmin(ctx, sec.AdminUsername, hash)
		if err != nil {
			return err
		}
		if created && logger != nil {
			logger.Info("bootstrapped initial admin user", slog.String("username", sec.AdminUsername))
		}
		return nil
	}

	count, err := repo.CountAdminUsers(ctx)
	if err != nil {
		return err
	}
	if count == 0 && logger != nil {
		logger.Warn("no admin_users configured and GATEWAY_ADMIN_PASSWORD is empty; control-plane login remains disabled until seeded")
	}
	return nil
}
