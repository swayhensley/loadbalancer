// A small load balancer. Visitors come to one address, and it shares them between several servers.
//
// The path of one request:
//
//	visitor -> limiter.go (asking too often?) -> balancer.go (pick a server, pass it on) -> server
//
// Beside that, health.go keeps checking which servers work, and metrics.go counts what happens.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os/signal"
	"syscall"
	"time"
)

// main starts everything, then waits until someone stops the program.
func main() {
	file := flag.String("config", "config.json", "the settings file")
	flag.Parse()
	config, err := LoadConfig(*file)
	if err != nil {
		log.Fatal(err)
	}

	// ctx is cancelled when you press Ctrl+C, or when Docker or Kubernetes asks the program to stop.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	metrics := NewMetrics()
	pool, err := NewPool(config.Servers)
	if err != nil {
		log.Fatal(err)
	}
	checker := NewHealthChecker(pool, config.HealthPath, config.HealthEvery())
	checker.CheckAll(ctx) // find out which servers work before the first visitor arrives
	go checker.Run(ctx)   // "go" runs this beside everything else

	limiter := NewLimiter(config.RequestsPerSecond, config.Burst)
	go limiter.CleanUp(ctx, time.Minute)

	// The public door, and a separate private door for the numbers.
	public := newHTTPServer(config.Listen, metrics.Watch(limiter.Protect(NewBalancer(pool, metrics), metrics)))
	admin := newHTTPServer(config.AdminListen, adminPages(pool, metrics))
	go serve(public, stop)
	go serve(admin, stop)
	log.Printf("sharing visitors on %s between %d servers; numbers are on %s/metrics", config.Listen, len(config.Servers), config.AdminListen)

	<-ctx.Done() // wait here until we are asked to stop
	log.Print("stopping: finishing the requests that are already running")
	finish, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := public.Shutdown(finish); err != nil {
		log.Printf("some requests did not finish in time: %v", err)
	}
	admin.Close()
}

// newHTTPServer makes a web server with time limits.
// Without them, someone could open thousands of slow connections and never finish, until nobody else fits.
func newHTTPServer(address string, handler http.Handler) *http.Server {
	return &http.Server{Addr: address, Handler: handler, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
}

// serve runs one web server. If it can't start, for example because the port is taken, the whole program stops.
func serve(server *http.Server, stop func()) {
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Printf("could not run on %s: %v", server.Addr, err)
		stop()
	}
}

// adminPages are for us, not for visitors: the numbers, and whether the load balancer itself is ready.
func adminPages(pool *Pool, metrics *Metrics) http.Handler {
	pages := http.NewServeMux()
	pages.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) { metrics.Write(w, pool) })
	// /healthz means "the program is running". Kubernetes restarts it when this fails.
	pages.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok\n")) })
	// /readyz means "send me visitors". With no working server behind it, the answer is no.
	pages.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if len(pool.Working()) == 0 {
			http.Error(w, "no working servers", http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ready\n"))
	})
	return pages
}
