package domain

import (
	"errors"
	"time"
)

var ErrDailyLimit = errors.New("daily transfer limit exceeded")

type TransferLimits struct {
	MinAmount  int64 `json:"min_amount_kopecks"`
	MaxAmount  int64 `json:"max_amount_kopecks"`
	DailyLimit int64 `json:"daily_limit_kopecks"`
}

type Usage struct {
	TransferLimits
	Spent     int64     `json:"spent_kopecks"`
	Remaining int64     `json:"remaining_kopecks"`
	ResetsAt  time.Time `json:"resets_at"`
}

func DayUTC(at time.Time) (time.Time, time.Time) {
	start := at.UTC().Truncate(24 * time.Hour)
	return start, start.Add(24 * time.Hour)
}

type HistoryFilter struct {
	Limit, Offset int
	From, To      *time.Time
	Type, ID      string
}

type StatementEntry struct {
	AccountID   string    `json:"account_id"`
	OperationID string    `json:"operation_id"`
	Type        string    `json:"operation_type"`
	Delta       int64     `json:"amount_delta_kopecks"`
	Currency    string    `json:"currency"`
	CreatedAt   time.Time `json:"created_at"`
}
