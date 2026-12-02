package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

const (
	port         = "8080"
	healthPath   = "/healthz"
	drainTimeout = 10 * time.Second
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "check the local server and exit")
	flag.Parse()
	if *healthcheck {
		if err := checkHealth("http://127.0.0.1:"+port+healthPath, os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	listener, err := net.Listen("tcp", ":"+port)
	if err != nil {
		log.Fatal(err)
	}
	if err := serve(ctx, listener, http.HandlerFunc(hello), os.Getenv("ALLOW_CRASH_TEST") == "1"); err != nil {
		log.Fatal(err)
	}
}

func hello(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprintln(w, "Hello from tinyHTTP!")
}

func checkHealth(url string, output io.Writer) error {
	client := &http.Client{
		Timeout: time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health check returned %s", resp.Status)
	}
	_, err = io.Copy(output, resp.Body)
	return err
}

func crashForTest(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
	if err := http.NewResponseController(w).Flush(); err != nil {
		log.Printf("acknowledging crash test: %v", err)
	}
	log.Print("exiting for crash recovery test")
	os.Exit(1)
}

func serve(ctx context.Context, listener net.Listener, work http.Handler, allowCrash bool) error {
	workMux := http.NewServeMux()
	workMux.Handle("GET /{$}", work)
	if allowCrash {
		workMux.HandleFunc("POST /debug/crash", crashForTest)
	}
	drain := &drainHandler{work: workMux, drained: make(chan struct{}), started: time.Now()}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+healthPath, drain.health)
	mux.Handle("/", drain)
	server := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 2 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	defer server.Close()

	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()
	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	// Leave the listener open so health probes can observe the drain.
	drain.startDrain()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), drainTimeout)
	defer cancel()
	select {
	case <-drain.drained:
		return server.Shutdown(shutdownCtx)
	case <-shutdownCtx.Done():
		return fmt.Errorf("draining requests: %w", shutdownCtx.Err())
	}
}

type drainHandler struct {
	work    http.Handler
	drained chan struct{}
	started time.Time

	mu       sync.Mutex
	draining bool
	active   int
}

type healthStatus struct {
	Status        string `json:"status"`
	UptimeSeconds int64  `json:"uptime_seconds"`
}

func (d *drainHandler) health(w http.ResponseWriter, _ *http.Request) {
	d.mu.Lock()
	draining := d.draining
	d.mu.Unlock()
	status := healthStatus{Status: "ok", UptimeSeconds: int64(time.Since(d.started) / time.Second)}
	w.Header().Set("Content-Type", "application/json")
	if draining {
		status.Status = "draining"
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	json.NewEncoder(w).Encode(status)
}

func (d *drainHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	if d.draining {
		d.mu.Unlock()
		http.Error(w, "draining", http.StatusServiceUnavailable)
		return
	}
	d.active++
	d.mu.Unlock()
	defer d.finishRequest()
	d.work.ServeHTTP(w, r)
}

func (d *drainHandler) startDrain() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.draining = true
	if d.active == 0 {
		close(d.drained)
	}
}

func (d *drainHandler) finishRequest() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.active--
	if d.draining && d.active == 0 {
		close(d.drained)
	}
}
