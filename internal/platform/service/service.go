package service

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/slipgraph/slipgraph/internal/audit"
	"github.com/slipgraph/slipgraph/internal/auth"
	"github.com/slipgraph/slipgraph/internal/chat"
	"github.com/slipgraph/slipgraph/internal/events"
	"github.com/slipgraph/slipgraph/internal/integrations"
	"github.com/slipgraph/slipgraph/internal/llm"
	"github.com/slipgraph/slipgraph/internal/meetings"
	"github.com/slipgraph/slipgraph/internal/platform/config"
	"github.com/slipgraph/slipgraph/internal/platform/database"
	"github.com/slipgraph/slipgraph/internal/platform/httpserver"
	"github.com/slipgraph/slipgraph/internal/platform/logging"
	"github.com/slipgraph/slipgraph/internal/platform/metrics"
	"github.com/slipgraph/slipgraph/internal/proposals"
	"github.com/slipgraph/slipgraph/internal/realtime"
	"github.com/slipgraph/slipgraph/internal/risk"
	"github.com/slipgraph/slipgraph/internal/search"
)

// Run starts the process and drains HTTP requests before closing dependency pools.
// The worker dispatches authorized transactional audit and risk consumers.
func Run(name, defaultAddr string) int {
	logger := logging.New(os.Stdout, "info")
	cfg, err := config.Load(defaultAddr)
	if err != nil {
		logger.Error("startup failed", logging.Failure(err))
		return 1
	}
	logger = logging.New(os.Stdout, cfg.LogLevel).With("service", name)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	startup, cancel := context.WithTimeout(ctx, 20*time.Second)
	pool, err := database.Open(startup, cfg.DatabaseURL)
	if err != nil {
		cancel()
		logger.Error("startup failed", logging.Failure(err))
		return 1
	}
	defer pool.Close()
	opts, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		cancel()
		logger.Error("startup failed", logging.Failure(err))
		return 1
	}
	opts.DialTimeout = 3 * time.Second
	opts.ReadTimeout = 2 * time.Second
	opts.WriteTimeout = 2 * time.Second
	cache := redis.NewClient(opts)
	defer func() { _ = cache.Close() }()
	err = cache.Ping(startup).Err()
	cancel()
	if err != nil {
		logger.Error("startup failed", logging.Failure(err))
		return 1
	}
	key, err := config.LoadAuthKey()
	if err != nil {
		logger.Error("startup failed", logging.Failure(err))
		return 1
	}
	identity, err := auth.New(pool, key)
	if err != nil {
		logger.Error("startup failed", logging.Failure(err))
		return 1
	}
	probes := []httpserver.Probe{pool.Ping, func(ctx context.Context) error { return cache.Ping(ctx).Err() }}
	if _, err := meetings.LoadConfig(); err != nil {
		logger.Error("startup failed", logging.Failure(err))
		return 1
	}
	github := integrations.NewGitHubWorker(identity)
	if name == "api" {
		githubConfig, err := integrations.GitHubFromEnv()
		if err != nil {
			logger.Error("startup failed")
			return 1
		}
		github = integrations.NewGitHub(identity, githubConfig)
	}
	broker := &realtime.Broker{Redis: cache}
	var handler http.Handler
	if name == "api" {
		endpoints, err := auth.NewHTTP(identity, config.PublicOrigin(), cfg.Environment == "production")
		if err != nil {
			logger.Error("startup failed", logging.Failure(err))
			return 1
		}
		endpoints.TrustedProxyHost = os.Getenv("TRUSTED_PROXY_HOST")
		gateway := realtime.New(ctx, endpoints, &chat.Store{Auth: identity}, broker)
		defer gateway.Shutdown()
		handler = httpserver.NewIntegratedAPI(logger, endpoints, gateway, github, probes...)
	} else {
		githubDone := make(chan struct{})
		go func() { defer close(githubDone); github.Run(ctx) }()
		defer func() { stop(); <-githubDone }()
		provider, err := llm.FromEnv()
		if err != nil {
			logger.Error("startup failed", logging.Failure(err))
			return 1
		}
		limits, err := proposals.LimitsFromEnv()
		if err != nil {
			logger.Error("startup failed", logging.Failure(err))
			return 1
		}
		transcriber, err := meetings.TranscriberFromEnv()
		if err != nil || (transcriber != nil && provider == nil) {
			logger.Error("startup failed", logging.Failure(err))
			return 1
		}
		if os.Getenv("EMBEDDING_PROVIDER") == "openai" && (os.Getenv("LLM_INPUT_MICROUSD_PER_TOKEN") == "" || os.Getenv("LLM_OUTPUT_MICROUSD_PER_TOKEN") == "") {
			logger.Error("startup failed")
			return 1
		}
		embedder, err := llm.EmbedderFromEnv()
		if err != nil {
			logger.Error("startup failed")
			return 1
		}
		budget, err := search.BudgetFromEnv()
		if err != nil {
			logger.Error("startup failed")
			return 1
		}
		searchStore := &search.Store{Auth: identity}
		searchRunner := &search.Runner{Store: searchStore, Embedder: embedder, Provider: provider, Logger: logger, DailyTokens: min(budget, limits.DailyTokens), DailyCostMicroUSD: limits.DailyCostMicroUSD, CostPerToken: max(limits.InputMicroUSD, limits.OutputMicroUSD)}
		searchDone := make(chan struct{})
		go func() { defer close(searchDone); searchRunner.Run(ctx) }()
		defer func() { stop(); <-searchDone }()
		proposalStore := &proposals.Store{Auth: identity}
		meetingRunner := &meetings.Runner{Store: meetings.DefaultStore(identity), Transcriber: transcriber, Probe: meetings.FFProbe{}, Proposals: proposalStore, Logger: logger}
		meetingDone := make(chan struct{})
		go func() { defer close(meetingDone); meetingRunner.Run(ctx) }()
		defer func() { stop(); <-meetingDone }()
		runner := &proposals.Runner{Store: proposalStore, Provider: provider, Limits: limits, Logger: logger}
		runnerDone := make(chan struct{})
		go func() { defer close(runnerDone); runner.Run(ctx) }()
		defer func() { stop(); <-runnerDone }()
		dispatcher := &events.Dispatcher{Pool: pool, Sessions: identity, Logger: logger, Consumers: []events.Consumer{{Name: "search-index-v1", Handle: searchStore.Consume}, {Name: "audit-v1", Handle: audit.Consume}, {Name: "risk-v1", Handle: risk.Consume}, {Name: "chat-fanout-v1", Handle: broker.Consume}, {Name: "proposal-executor-v1", Handle: proposalStore.Consume}}}
		if provider != nil {
			dispatcher.Consumers = append(dispatcher.Consumers, events.Consumer{Name: "delay-detection-v1", Handle: proposalStore.ConsumeMessage})
		}
		backlog := &events.Backlog{Pool: pool, Sessions: identity, Logger: logger}
		backlogDone := make(chan struct{})
		go func() { defer close(backlogDone); backlog.Run(ctx) }()
		defer func() { stop(); <-backlogDone }()
		done := make(chan struct{})
		go func() { defer close(done); dispatcher.Run(ctx) }()
		defer func() { stop(); <-done }()
		handler = httpserver.New(logger, probes...)
	}
	server := &http.Server{Addr: cfg.HTTPAddr, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 120 * time.Second, WriteTimeout: 120 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10, ErrorLog: slog.NewLogLogger(logger.Handler(), slog.LevelError)}
	result := make(chan error, 2)
	if cfg.MetricsAddr != "" {
		metrics.Version(os.Getenv("SLIPGRAPH_VERSION"))
		private := &http.Server{Addr: cfg.MetricsAddr, Handler: httpserver.NewMetrics(logger), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10, ErrorLog: slog.NewLogLogger(logger.Handler(), slog.LevelError)}
		defer func() { _ = private.Close() }()
		go func() {
			if err := private.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				result <- err
			}
		}()
	}
	go func() { result <- server.ListenAndServe() }()
	logger.Info("starting")
	select {
	case err := <-result:
		if !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server failed", logging.Failure(err))
			return 1
		}
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			logger.Error("shutdown failed", logging.Failure(err))
			return 1
		}
		if err := <-result; !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server failed", logging.Failure(err))
			return 1
		}
	}
	logger.Info("stopped")
	return 0
}
