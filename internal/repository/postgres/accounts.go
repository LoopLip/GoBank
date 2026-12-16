package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/LoopLip/GoBank/internal/domain"
)

type Accounts struct{ pool *pgxpool.Pool }

func NewAccounts(pool *pgxpool.Pool) *Accounts { return &Accounts{pool} }

const accountFields = "id,user_id,account_type,currency,balance,created_at,updated_at"

func scanAccount(row pgx.Row) (domain.Account, error) {
	var a domain.Account
	err := row.Scan(&a.ID, &a.UserID, &a.Type, &a.Currency, &a.Balance, &a.CreatedAt, &a.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Account{}, domain.ErrAccountMissing
	}
	if err != nil {
		return domain.Account{}, fmt.Errorf("read account: %w", err)
	}
	return a, nil
}

func (s *Accounts) Open(ctx context.Context, owner string) (domain.Account, error) {
	return scanAccount(s.pool.QueryRow(ctx, "INSERT INTO accounts(user_id) VALUES ($1) RETURNING "+accountFields, owner))
}

func (s *Accounts) Owned(ctx context.Context, owner, id string) (domain.Account, error) {
	return scanAccount(s.pool.QueryRow(ctx, "SELECT "+accountFields+" FROM accounts WHERE user_id=$1 AND id=$2 AND account_type='user'", owner, id))
}

func (s *Accounts) List(ctx context.Context, owner string, limit, offset int) ([]domain.Account, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+accountFields+` FROM accounts
 WHERE user_id=$1 AND account_type='user'
 ORDER BY created_at DESC,id DESC LIMIT $2 OFFSET $3`, owner, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list accounts: %w", err)
	}
	defer rows.Close()
	accounts := make([]domain.Account, 0, limit)
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		accounts = append(accounts, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate accounts: %w", err)
	}
	return accounts, nil
}
