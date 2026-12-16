package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/LoopLip/GoBank/internal/repository/postgres"
)

func main() { os.Exit(run()) }

func run() int {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		fmt.Fprintln(os.Stderr, "DATABASE_URL is required")
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		fmt.Fprintln(os.Stderr, "invalid database configuration")
		return 2
	}
	defer pool.Close()
	report, err := postgres.NewReconciler(pool).Check(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "reconciliation could not complete")
		return 2
	}
	if err := json.NewEncoder(os.Stdout).Encode(report); err != nil {
		return 2
	}
	if !report.Consistent {
		return 1
	}
	return 0
}
