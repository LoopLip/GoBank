package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestShutdown(t *testing.T) {
	for _, force := range []bool{false, true} {
		name, timeout := "drain", 2*time.Second
		if force {
			name, timeout = "deadline", 50*time.Millisecond
		}
		t.Run(name, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ln.Close() }()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			draining := make(chan struct{})
			finished := make(chan error, 1)
			s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				cancel()
				if force {
					<-r.Context().Done()
				} else {
					<-draining
				}
				finished <- r.Context().Err()
				w.WriteHeader(204)
			})}
			s.RegisterOnShutdown(func() { close(draining) })
			done := make(chan error, 1)
			go func() { done <- serve(ctx, s, ln, timeout) }()
			client := http.Client{Timeout: 4 * time.Second}
			resp, getErr := client.Get("http://" + ln.Addr().String())
			if resp != nil {
				defer func() { _ = resp.Body.Close() }()
			}
			if !force && (getErr != nil || resp.StatusCode != 204) {
				t.Fatalf("request failed: %v", getErr)
			}
			select {
			case err := <-done:
				if force && !errors.Is(err, context.DeadlineExceeded) || !force && err != nil {
					t.Fatalf("shutdown: %v", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("server did not stop")
			}
			select {
			case err := <-finished:
				if force != errors.Is(err, context.Canceled) {
					t.Fatalf("request context: %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("handler did not stop")
			}
		})
	}
}
