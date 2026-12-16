package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/term"

	"github.com/LoopLip/GoBank/internal/domain"
	"github.com/LoopLip/GoBank/internal/repository/postgres"
	"github.com/LoopLip/GoBank/internal/service"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func readPassword() (string, error) {
	fd := int(os.Stdin.Fd())
	if term.IsTerminal(fd) {
		fmt.Fprint(os.Stderr, "Password: ")
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
	scanner := bufio.NewScanner(os.Stdin)
	if !scanner.Scan() {
		return "", errors.New("password required on stdin")
	}
	return scanner.Text(), nil
}

func run() error {
	if len(os.Args) != 2 {
		return errors.New("usage: admin EMAIL (password via stdin)")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return errors.New("DATABASE_URL is required")
	}
	password, err := readPassword()
	if err != nil {
		return errors.New("cannot read password")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return errors.New("invalid database configuration")
	}
	defer pool.Close()
	user, err := service.CreateAdmin(ctx, postgres.NewUsers(pool), os.Args[1], password)
	if errors.Is(err, domain.ErrInvalidInput) || errors.Is(err, domain.ErrEmailTaken) {
		return err
	}
	if err != nil {
		return errors.New("cannot create administrator; check database connection and privileges")
	}
	fmt.Println(user.ID)
	return nil
}
