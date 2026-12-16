package observability

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type Metrics struct {
	Handler                       http.Handler
	requests, failures, movements *prometheus.CounterVec
	duration                      *prometheus.HistogramVec
	transactions                  prometheus.Histogram
	retries, dbErrors             prometheus.Counter
}

func New() *Metrics {
	registry := prometheus.NewRegistry()
	m := &Metrics{
		requests:     prometheus.NewCounterVec(prometheus.CounterOpts{Name: "gobank_http_requests_total", Help: "Completed HTTP requests."}, []string{"method", "route", "status"}),
		failures:     prometheus.NewCounterVec(prometheus.CounterOpts{Name: "gobank_http_errors_total", Help: "HTTP error responses."}, []string{"code"}),
		movements:    prometheus.NewCounterVec(prometheus.CounterOpts{Name: "gobank_operations_total", Help: "Financial command responses by outcome."}, []string{"operation_type", "outcome"}),
		duration:     prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "gobank_http_duration_seconds", Help: "Request latency."}, []string{"route"}),
		transactions: prometheus.NewHistogram(prometheus.HistogramOpts{Name: "gobank_transaction_duration_seconds", Help: "Write transaction attempt duration."}),
		retries:      prometheus.NewCounter(prometheus.CounterOpts{Name: "gobank_transaction_retries_total", Help: "Retried write transactions."}),
		dbErrors:     prometheus.NewCounter(prometheus.CounterOpts{Name: "gobank_postgres_errors_total", Help: "PostgreSQL errors during write transactions."}),
	}
	registry.MustRegister(m.requests, m.failures, m.movements, m.duration, m.transactions, m.retries, m.dbErrors)
	m.Handler = promhttp.HandlerFor(registry, promhttp.HandlerOpts{})
	return m
}

func (m *Metrics) Transaction(d time.Duration, retry, dbError bool) {
	m.transactions.Observe(d.Seconds())
	if retry {
		m.retries.Inc()
	}
	if dbError {
		m.dbErrors.Inc()
	}
}

func (m *Metrics) Request(method, route string, status int, code string, d time.Duration) string {
	if method != "GET" && method != "POST" {
		method = "OTHER"
	}
	m.requests.WithLabelValues(method, route, strconv.Itoa(status)).Inc()
	m.duration.WithLabelValues(route).Observe(d.Seconds())
	if status >= 400 {
		m.failures.WithLabelValues(code).Inc()
	}
	if method != "POST" {
		return ""
	}
	var kind string
	switch route {
	case "/api/v1/transfers":
		kind = "transfer"
	case "/api/v1/admin/accounts/{id}/top-ups":
		kind = "top_up"
	case "/api/v1/admin/transfers/{id}/reversal":
		kind = "reversal"
	default:
		return ""
	}
	outcome := "failed"
	switch status {
	case 201:
		outcome = "created"
	case 200:
		outcome = "replay"
	}
	m.movements.WithLabelValues(kind, outcome).Inc()
	return kind
}
