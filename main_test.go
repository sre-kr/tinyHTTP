package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"
)

func TestServeDrainsInFlightRequest(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	releaseRequest := sync.OnceFunc(func() { close(release) })
	defer releaseRequest()

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- serve(ctx, listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			started <- struct{}{}
			<-release
			hello(w, r)
		}), false)
	}()

	baseURL := "http://" + listener.Addr().String()
	var payload bytes.Buffer
	if err := checkHealth(baseURL+healthPath, &payload); err != nil {
		t.Fatalf("ready server failed health check: %v", err)
	}
	var ready healthStatus
	if err := json.Unmarshal(payload.Bytes(), &ready); err != nil || ready.Status != "ok" || ready.UptimeSeconds < 0 {
		t.Fatalf("unexpected health JSON %q: %v", payload.String(), err)
	}
	client := &http.Client{Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	crash, err := client.Post(baseURL+"/debug/crash", "text/plain", nil)
	if err != nil {
		t.Fatal(err)
	}
	crash.Body.Close()
	if crash.StatusCode != http.StatusNotFound {
		t.Fatalf("disabled crash endpoint returned %d, want 404", crash.StatusCode)
	}
	type result struct {
		status int
		body   string
		err    error
	}
	get := func(path string) result {
		resp, err := client.Get(baseURL + path)
		if err != nil {
			return result{err: err}
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		return result{status: resp.StatusCode, body: string(body), err: err}
	}
	inFlight := make(chan result, 1)
	go func() { inFlight <- get("/") }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("work request did not start")
	}
	cancel()

	deadline := time.Now().Add(time.Second)
	for {
		health := get(healthPath)
		if health.err != nil {
			t.Fatalf("health probe could not reach the draining server: %v", health.err)
		}
		if health.status == http.StatusServiceUnavailable {
			var draining healthStatus
			if err := json.Unmarshal([]byte(health.body), &draining); err != nil || draining.Status != "draining" {
				t.Errorf("unexpected drain health JSON %q: %v", health.body, err)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("health status during drain = %d, want 503", health.status)
		}
		time.Sleep(time.Millisecond)
	}
	if err := checkHealth(baseURL+healthPath, io.Discard); err == nil {
		t.Error("draining server passed health check")
	}
	if got := get("/"); got.err != nil || got.status != http.StatusServiceUnavailable {
		t.Errorf("new request during drain = %+v, want 503", got)
	}
	releaseRequest()
	if got := <-inFlight; got.err != nil || got.status != http.StatusOK || got.body != "Hello from tinyHTTP!\n" {
		t.Errorf("in-flight request = %+v, want 200 with greeting", got)
	}
	select {
	case err := <-serveErr:
		if err != nil {
			t.Fatalf("graceful shutdown failed: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server did not exit after the in-flight request completed")
	}
	if err := checkHealth(baseURL+healthPath, io.Discard); err == nil {
		t.Error("stopped server passed health check")
	}
}
