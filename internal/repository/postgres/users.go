package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/LoopLip/GoBank/internal/domain"
)

type Users struct{ pool *pgxpool.Pool }

func NewUsers(pool *pgxpool.Pool) *Users { return &Users{pool} }

func (u *Users) Insert(ctx context.Context, email, hash string) (domain.User, error) {
	return u.insert(ctx, "INSERT INTO users(email,password_hash) VALUES ($1,$2) RETURNING id,email,role", email, hash)
}

func (u *Users) InsertAdmin(ctx context.Context, email, hash string) (domain.User, error) {
	return u.insert(ctx, "INSERT INTO users(email,password_hash,role) VALUES ($1,$2,'admin') RETURNING id,email,role", email, hash)
}

func (u *Users) insert(ctx context.Context, query, email, hash string) (domain.User, error) {
	var user domain.User
	err := u.pool.QueryRow(ctx, query, email, hash).Scan(&user.ID, &user.Email, &user.Role)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "users_email_key" {
		return domain.User{}, domain.ErrEmailTaken
	}
	if err != nil {
		return domain.User{}, fmt.Errorf("insert user: %w", err)
	}
	return user, nil
}

func (u *Users) Credentials(ctx context.Context, email string) (domain.User, string, error) {
	var user domain.User
	var hash string
	err := u.pool.QueryRow(ctx, "SELECT id,email,role,password_hash FROM users WHERE email=$1", email).Scan(&user.ID, &user.Email, &user.Role, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.User{}, "", domain.ErrUserMissing
	}
	if err != nil {
		return domain.User{}, "", fmt.Errorf("lookup credentials: %w", err)
	}
	return user, hash, nil
}

func (u *Users) ByID(ctx context.Context, id string) (domain.User, error) {
	var user domain.User
	err := u.pool.QueryRow(ctx, "SELECT id,email,role FROM users WHERE id=$1", id).Scan(&user.ID, &user.Email, &user.Role)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.User{}, domain.ErrUserMissing
	}
	if err != nil {
		return domain.User{}, fmt.Errorf("lookup user: %w", err)
	}
	return user, nil
}
