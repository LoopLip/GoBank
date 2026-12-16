package config

import (
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/LoopLip/GoBank/internal/domain"
)

const (
	MaxAmount     = domain.MaxAmount
	MaxDailyLimit = 500_000_000
)

type Config struct {
	Environment           string
	LogLevel              slog.Level
	HTTP                  HTTP
	DB                    Database
	JWT                   JWT
	Transfer              Transfer
	TransactionTimeout    time.Duration
	TransactionMaxRetries int
}

type HTTP struct {
	Port                                                                       int
	ReadTimeout, ReadHeaderTimeout, WriteTimeout, IdleTimeout, ShutdownTimeout time.Duration
}

type Database struct {
	URL                      string
	MaxConns, MinConns       int32
	MaxLifetime, MaxIdleTime time.Duration
}

type JWT struct {
	Secret, Issuer string
	TTL            time.Duration
}

// Transfer limits are expressed in kopecks.
type Transfer struct {
	MinAmount, MaxAmount, DailyLimit int64
}

func Load() (Config, error) {
	return load(os.LookupEnv)
}

func load(lookup func(string) (string, bool)) (Config, error) {
	value := func(key, fallback string) string {
		if s, ok := lookup(key); ok {
			return s
		}
		return fallback
	}
	var err error
	invalid := func(key string) {
		if err == nil {
			err = fmt.Errorf("invalid or missing %s", key)
		}
	}
	number := func(key string, fallback, min, max int64) int64 {
		n, e := strconv.ParseInt(value(key, strconv.FormatInt(fallback, 10)), 10, 64)
		if e != nil || n < min || n > max {
			invalid(key)
		}
		return n
	}
	duration := func(key, fallback string) time.Duration {
		d, e := time.ParseDuration(value(key, fallback))
		if e != nil || d <= 0 {
			invalid(key)
		}
		return d
	}

	var c Config
	c.Environment = value("APP_ENV", "development")
	switch c.Environment {
	case "development", "test", "production":
	default:
		invalid("APP_ENV")
	}
	if e := c.LogLevel.UnmarshalText([]byte(value("LOG_LEVEL", "info"))); e != nil {
		invalid("LOG_LEVEL")
	}
	c.HTTP = HTTP{
		Port:              int(number("HTTP_PORT", 8080, 1, 65535)),
		ReadTimeout:       duration("HTTP_READ_TIMEOUT", "10s"),
		ReadHeaderTimeout: duration("HTTP_READ_HEADER_TIMEOUT", "5s"),
		WriteTimeout:      duration("HTTP_WRITE_TIMEOUT", "15s"),
		IdleTimeout:       duration("HTTP_IDLE_TIMEOUT", "60s"),
		ShutdownTimeout:   duration("SHUTDOWN_TIMEOUT", "10s"),
	}
	c.DB = Database{
		URL:         value("DATABASE_URL", ""),
		MaxConns:    int32(number("DB_MAX_CONNS", 10, 1, 1000)),
		MinConns:    int32(number("DB_MIN_CONNS", 1, 0, 1000)),
		MaxLifetime: duration("DB_CONN_MAX_LIFETIME", "1h"),
		MaxIdleTime: duration("DB_CONN_MAX_IDLE_TIME", "15m"),
	}
	u, e := url.Parse(c.DB.URL)
	if e != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Hostname() == "" || u.Fragment != "" {
		invalid("DATABASE_URL")
	}
	if c.DB.MinConns > c.DB.MaxConns {
		invalid("DB_MIN_CONNS")
	}
	c.JWT = JWT{
		Secret: value("JWT_SECRET", ""),
		Issuer: strings.TrimSpace(value("JWT_ISSUER", "gobank")),
		TTL:    duration("ACCESS_TOKEN_TTL", "15m"),
	}
	if len(strings.TrimSpace(c.JWT.Secret)) < 32 {
		invalid("JWT_SECRET")
	}
	if c.JWT.Issuer == "" {
		invalid("JWT_ISSUER")
	}
	if c.JWT.TTL < time.Second || c.JWT.TTL > 24*time.Hour {
		invalid("ACCESS_TOKEN_TTL")
	}
	c.Transfer = Transfer{
		MinAmount:  number("TRANSFER_MIN_AMOUNT", 1, 1, MaxAmount),
		MaxAmount:  number("TRANSFER_MAX_AMOUNT", MaxAmount, 1, MaxAmount),
		DailyLimit: number("TRANSFER_DAILY_LIMIT", MaxDailyLimit, 1, MaxDailyLimit),
	}
	if c.Transfer.MinAmount > c.Transfer.MaxAmount {
		invalid("TRANSFER_MIN_AMOUNT")
	}
	if c.Transfer.MaxAmount > c.Transfer.DailyLimit {
		invalid("TRANSFER_DAILY_LIMIT")
	}
	c.TransactionMaxRetries = int(number("TRANSACTION_MAX_RETRIES", 2, 0, 10))
	c.TransactionTimeout = duration("TRANSACTION_TIMEOUT", "5s")
	if err != nil {
		return Config{}, err
	}
	return c, nil
}
