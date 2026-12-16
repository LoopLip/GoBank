package config

import (
	"log/slog"
	"strings"
	"testing"
	"time"
)

func settings(overrides map[string]string) (Config, error) {
	env := map[string]string{"DATABASE_URL": "postgres://localhost/bank", "JWT_SECRET": strings.Repeat("x", 32)}
	for k, v := range overrides {
		env[k] = v
	}
	return load(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
}

func TestDefaults(t *testing.T) {
	c, err := settings(nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTP.Port != 8080 || c.DB.MaxConns != 10 || c.JWT.TTL != 15*time.Minute || c.Transfer != (Transfer{MinAmount: 1, MaxAmount: 100_000_000, DailyLimit: 500_000_000}) || c.TransactionMaxRetries != 2 {
		t.Fatal("unexpected defaults")
	}
}

func TestOverrides(t *testing.T) {
	c, err := settings(map[string]string{
		"APP_ENV": "test", "LOG_LEVEL": "debug", "HTTP_PORT": "65535", "DB_MIN_CONNS": "0",
		"TRANSACTION_MAX_RETRIES": "0", "TRANSACTION_TIMEOUT": "250ms",
		"TRANSFER_MIN_AMOUNT": "5", "TRANSFER_MAX_AMOUNT": "5", "TRANSFER_DAILY_LIMIT": "5",
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.Environment != "test" || c.LogLevel != slog.LevelDebug || c.HTTP.Port != 65535 || c.DB.MinConns != 0 || c.TransactionMaxRetries != 0 || c.TransactionTimeout != 250*time.Millisecond || c.Transfer != (Transfer{MinAmount: 5, MaxAmount: 5, DailyLimit: 5}) {
		t.Fatal("overrides ignored")
	}
}

func TestInvalidSettings(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"APP_ENV", "unknown"}, {"LOG_LEVEL", "bad"}, {"HTTP_PORT", "0"}, {"HTTP_PORT", "65536"},
		{"DATABASE_URL", ""}, {"DATABASE_URL", "postgres://private%zz@host/db"}, {"DATABASE_URL", "http://host"},
		{"DB_MIN_CONNS", "11"}, {"DB_MAX_CONNS", "0"}, {"DB_CONN_MAX_IDLE_TIME", "-1s"},
		{"JWT_SECRET", ""}, {"JWT_SECRET", "private"}, {"JWT_ISSUER", " "}, {"ACCESS_TOKEN_TTL", "25h"},
		{"HTTP_WRITE_TIMEOUT", "0s"}, {"SHUTDOWN_TIMEOUT", "bad"},
		{"TRANSFER_MIN_AMOUNT", "0"}, {"TRANSFER_MAX_AMOUNT", "100000001"}, {"TRANSFER_MAX_AMOUNT", "1.5"},
		{"TRANSFER_DAILY_LIMIT", "500000001"}, {"TRANSFER_DAILY_LIMIT", "99999999"},
		{"TRANSACTION_MAX_RETRIES", "-1"}, {"TRANSACTION_TIMEOUT", ""},
	} {
		t.Run(tc.key, func(t *testing.T) {
			c, err := settings(map[string]string{tc.key: tc.value})
			if err == nil || !strings.Contains(err.Error(), tc.key) || strings.Contains(err.Error(), "private") || c != (Config{}) {
				t.Fatalf("expected sanitized error for %s", tc.key)
			}
		})
	}
}

func TestInvertedRange(t *testing.T) {
	if _, err := settings(map[string]string{"TRANSFER_MIN_AMOUNT": "2", "TRANSFER_MAX_AMOUNT": "1"}); err == nil {
		t.Fatal("accepted inverted limits")
	}
}
