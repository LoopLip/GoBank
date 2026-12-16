package domain

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
)

func operation() Operation {
	return Operation{ID: uuid.NewString(), Type: Transfer, SourceAccountID: uuid.NewString(),
		DestinationAccountID: uuid.NewString(), Amount: 200000, Currency: RUB, InitiatedBy: uuid.NewString(), CreatedAt: time.Now().UTC()}
}

func TestLedgerPair(t *testing.T) {
	for _, kind := range []string{Transfer, TopUp, Reversal} {
		t.Run(kind, func(t *testing.T) {
			op := operation()
			op.Type = kind
			if kind == Reversal {
				op.OriginalOperationID = uuid.NewString()
			}
			source := Account{ID: op.SourceAccountID, Type: "user", Currency: RUB, Balance: MaxAmount}
			if kind == TopUp {
				source.Type = "system"
				source.Balance = 0
			}
			dest := Account{ID: op.DestinationAccountID, Type: "user", Currency: RUB, Balance: 100}
			for _, amount := range []int64{1, 200000, MaxAmount} {
				op.Amount = amount
				pair, err := op.Entries()
				if err != nil {
					t.Fatal(err)
				}
				if pair[0].AmountDelta != -amount || pair[1].AmountDelta != amount || pair[0].AccountID != source.ID || pair[1].AccountID != dest.ID {
					t.Fatal("incorrect posting")
				}
				for _, entry := range pair {
					if entry.OperationID != op.ID || entry.CreatedAt != op.CreatedAt {
						t.Fatal("inconsistent operation metadata")
					}
				}
				a, b, err := op.Balances(source, dest)
				if err != nil || a != source.Balance-amount || b != dest.Balance+amount || a+b != source.Balance+dest.Balance {
					t.Fatalf("balances %d %d: %v", a, b, err)
				}
			}
		})
	}
}

func TestInvalidOperation(t *testing.T) {
	for _, amount := range []int64{math.MinInt64, -1, 0, MaxAmount + 1, math.MaxInt64} {
		op := operation()
		op.Amount = amount
		if pair, err := op.Entries(); !errors.Is(err, ErrInvalidAmount) || pair != [2]Entry{} {
			t.Fatal(amount)
		}
	}
	for name, change := range map[string]func(*Operation){
		"same":                func(o *Operation) { o.DestinationAccountID = o.SourceAccountID },
		"bad ID":              func(o *Operation) { o.ID = "bad" },
		"actor":               func(o *Operation) { o.InitiatedBy = "" },
		"currency":            func(o *Operation) { o.Currency = "USD" },
		"timestamp":           func(o *Operation) { o.CreatedAt = time.Time{} },
		"type":                func(o *Operation) { o.Type = "withdraw" },
		"unexpected original": func(o *Operation) { o.OriginalOperationID = uuid.NewString() },
		"missing original":    func(o *Operation) { o.Type = Reversal },
		"self reference":      func(o *Operation) { o.Type = Reversal; o.OriginalOperationID = o.ID },
	} {
		t.Run(name, func(t *testing.T) {
			op := operation()
			change(&op)
			want := ErrInvalidOperation
			if name == "same" {
				want = ErrSameAccount
			}
			if pair, err := op.Entries(); !errors.Is(err, want) || pair != [2]Entry{} {
				t.Fatal(err)
			}
		})
	}
}

func TestBalanceBounds(t *testing.T) {
	for _, tc := range []struct {
		kind                 string
		balance, delta, want int64
		err                  error
	}{
		{"user", 1, -1, 0, nil},
		{"user", 0, -1, 0, ErrInsufficientFunds},
		{"user", MaxUserBalance - 1, 1, MaxUserBalance, nil},
		{"user", MaxUserBalance, 1, 0, ErrBalanceLimit},
		{"user", math.MaxInt64, 1, 0, ErrBalanceLimit},
		{"user", math.MinInt64, -1, 0, ErrBalanceLimit},
		{"user", 1, math.MaxInt64, 0, ErrBalanceLimit},
		{"system", -1, math.MinInt64, 0, ErrBalanceLimit},
		{"system", -MaxSystemBalance + 1, -1, -MaxSystemBalance, nil},
		{"system", -MaxSystemBalance, -1, 0, ErrBalanceLimit},
		{"system", MaxSystemBalance, 1, 0, ErrBalanceLimit},
	} {
		got, err := (Account{Type: tc.kind, Balance: tc.balance}).after(tc.delta)
		if got != tc.want || !errors.Is(err, tc.err) {
			t.Fatalf("%+v got %d %v", tc, got, err)
		}
	}
}

func TestBalancesRejectInvalidPair(t *testing.T) {
	op := operation()
	a := Account{ID: op.SourceAccountID, Type: "user", Currency: RUB, Balance: op.Amount}
	b := Account{ID: op.DestinationAccountID, Type: "user", Currency: RUB}
	for _, tc := range []struct {
		change func(*Account, *Account)
		want   error
	}{
		{func(a, b *Account) { a.Balance-- }, ErrInsufficientFunds},
		{func(a, b *Account) { b.Balance = MaxUserBalance }, ErrBalanceLimit},
		{func(a, b *Account) { a.Type = "system" }, ErrInvalidOperation},
		{func(a, b *Account) { b.Type = "system" }, ErrInvalidOperation},
		{func(a, b *Account) { a.Currency = "USD" }, ErrInvalidOperation},
		{func(a, b *Account) { b.ID = a.ID }, ErrInvalidOperation},
	} {
		src, dst := a, b
		tc.change(&src, &dst)
		x, y, err := op.Balances(src, dst)
		if !errors.Is(err, tc.want) || x != 0 || y != 0 {
			t.Fatal(err)
		}
	}
}
