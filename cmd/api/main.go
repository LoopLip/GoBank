package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/LoopLip/GoBank/internal/auth"
	"github.com/LoopLip/GoBank/internal/config"
	"github.com/LoopLip/GoBank/internal/database"
	"github.com/LoopLip/GoBank/internal/handler"
	"github.com/LoopLip/GoBank/internal/observability"
	"github.com/LoopLip/GoBank/internal/repository/postgres"
	"github.com/LoopLip/GoBank/internal/service"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("configuration failed", "error", err)
		os.Exit(1)
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err = run(ctx, cfg, logger)
	stop()
	if err != nil {
		logger.Error("HTTP server failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	pool, err := database.Open(ctx, cfg.DB)
	if err != nil {
		return err
	}
	defer pool.Close()
	c := cfg.HTTP
	tokens := auth.NewTokens(cfg.JWT)
	users, err := service.NewUsers(postgres.NewUsers(pool), tokens)
	if err != nil {
		return err
	}
	metrics := observability.New()
	router := handler.MonitoredRouter(logger, c.WriteTimeout-c.WriteTimeout/10, pool.Ping, metrics)
	handler.UserRoutes(router, users, tokens)
	accounts := service.NewAccounts(postgres.NewAccounts(pool))
	handler.AccountRoutes(router, accounts, tokens)
	runner := database.NewRunner(pool, cfg.TransactionTimeout, cfg.TransactionMaxRetries).WithObserver(metrics)
	transfers := service.NewTransfers(runner, postgres.Ledger{}, cfg.Transfer)
	history := service.NewHistory(postgres.NewHistory(pool), accounts, cfg.Transfer)
	handler.HistoryRoutes(router, history, transfers, tokens)
	handler.AdminMovementRoutes(router, service.NewAdminMovements(runner, postgres.Ledger{}), tokens)
	handler.ReconciliationRoute(router, postgres.NewReconciler(pool), tokens)
	ln, err := net.Listen("tcp", ":"+strconv.Itoa(c.Port))
	if err != nil {
		return err
	}
	server := &http.Server{
		Handler:     router,
		ReadTimeout: c.ReadTimeout, ReadHeaderTimeout: c.ReadHeaderTimeout,
		WriteTimeout: c.WriteTimeout, IdleTimeout: c.IdleTimeout,
		ErrorLog: slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}
	logger.Info("HTTP listening", "port", c.Port)
	return serve(ctx, server, ln, c.ShutdownTimeout)
}

func serve(ctx context.Context, server *http.Server, ln net.Listener, timeout time.Duration) error {
	// Keep active requests alive until the drain deadline.
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	server.BaseContext = func(net.Listener) context.Context { return base }
	done := make(chan error, 1)
	go func() { done <- server.Serve(ln) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	drain, stop := context.WithTimeout(context.Background(), timeout)
	defer stop()
	err := server.Shutdown(drain)
	if err != nil {
		cancel()
		err = errors.Join(err, server.Close())
	}
	if serveErr := <-done; !errors.Is(serveErr, http.ErrServerClosed) {
		return errors.Join(err, serveErr)
	}
	return err
}
