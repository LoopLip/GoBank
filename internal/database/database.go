package database

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/LoopLip/GoBank/internal/config"
)

func Open(ctx context.Context, c config.Database) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(c.URL)
	if err != nil {
		return nil, errors.New("invalid database configuration")
	}
	cfg.MinConns, cfg.MaxConns = c.MinConns, c.MaxConns
	cfg.MaxConnLifetime, cfg.MaxConnIdleTime = c.MaxLifetime, c.MaxIdleTime
	cfg.ConnConfig.RuntimeParams["timezone"] = "UTC"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, errors.New("cannot initialize database pool")
	}
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if pool.Ping(probe) != nil {
		pool.Close()
		return nil, errors.New("database unavailable")
	}
	return pool, nil
}

type Observer interface {
	Transaction(duration time.Duration, retry, dbError bool)
}

type Runner struct {
	observer Observer
	pool     *pgxpool.Pool
	timeout  time.Duration
	retries  int
}

func NewRunner(pool *pgxpool.Pool, timeout time.Duration, retries int) *Runner {
	return &Runner{pool: pool, timeout: timeout, retries: retries}
}

func (r *Runner) WithObserver(o Observer) *Runner {
	r.observer = o
	return r
}

// Write may re-run fn after a confirmed database abort. Keep external effects outside fn.
func (r *Runner) Write(ctx context.Context, fn func(context.Context, pgx.Tx) error) error {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	for attempt := 0; ; attempt++ {
		start := time.Now()
		err := r.once(ctx, fn)
		var pgErr *pgconn.PgError
		dbError := errors.As(err, &pgErr)
		if r.observer != nil {
			r.observer.Transaction(time.Since(start), attempt > 0, dbError)
		}
		if attempt >= r.retries || !dbError || (pgErr.Code != "40001" && pgErr.Code != "40P01") {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 10 * time.Millisecond):
		}
	}
}

func (r *Runner) once(ctx context.Context, fn func(context.Context, pgx.Tx) error) error {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	if err := fn(ctx, tx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}
