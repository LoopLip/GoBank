package main

import (
	"context"
	"database/sql"
	"log"
	"os"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

func main() {
	if len(os.Args) != 2 || (os.Args[1] != "up" && os.Args[1] != "down" && os.Args[1] != "status") {
		log.Fatal("usage: migrate up|down|status (down permanently deletes data)")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Fatal("DATABASE_URL is required")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		log.Fatal("invalid database configuration")
	}
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if db.PingContext(ctx) != nil {
		log.Fatal("database unavailable")
	}
	if err := goose.SetDialect("postgres"); err != nil {
		log.Fatal(err)
	}
	if err := goose.RunContext(ctx, os.Args[1], db, "migrations"); err != nil {
		log.Fatal(err)
	}
	if password := os.Getenv("APP_DB_PASSWORD"); os.Args[1] == "up" && password != "" {
		if err := grantApp(ctx, db, password); err != nil {
			log.Fatal("cannot provision gobank_app")
		}
	}
}

func grantApp(ctx context.Context, db *sql.DB, password string) error {
	grants, err := os.ReadFile("scripts/grants.sql")
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var create string
	if err := tx.QueryRowContext(ctx, `SELECT CASE WHEN EXISTS(SELECT 1 FROM pg_roles WHERE rolname='gobank_app')
 THEN '' ELSE format('CREATE ROLE gobank_app LOGIN PASSWORD %L',$1::text) END`, password).Scan(&create); err != nil {
		return err
	}
	if create != "" {
		if _, err := tx.ExecContext(ctx, create); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, string(grants)); err != nil {
		return err
	}
	return tx.Commit()
}
