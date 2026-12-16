package domain

import (
	"errors"
	"time"
)

var ErrInvalidPage = errors.New("invalid pagination")
var ErrAccountMissing = errors.New("account not found")

type Account struct {
	ID        string    `json:"id"`
	UserID    string    `json:"user_id"`
	Type      string    `json:"account_type"`
	Currency  string    `json:"currency"`
	Balance   int64     `json:"balance_kopecks"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
