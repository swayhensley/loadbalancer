package main

import (
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"
)

// The time groups in seconds. "0.01" counts the requests that took 10 milliseconds or less.
var timeGroups = []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 5}

// Metrics counts what happens. Prometheus reads the counts every few seconds, and Grafana draws them.
type Metrics struct {
	mu       sync.Mutex
	visitors map[int]uint64       // answers to visitors, by status code
	servers  map[[2]string]uint64 // answers from servers, by server and status code
	failed   map[string]uint64    // times a server gave no answer
	limited  uint64               // requests refused by the limiter
	groups   []uint64             // requests in each time group
	seconds  float64              // all request times added up
	count    uint64
}

// NewMetrics starts every count at zero.
func NewMetrics() *Metrics {
	return &Metrics{visitors: map[int]uint64{}, servers: map[[2]string]uint64{}, failed: map[string]uint64{}, groups: make([]uint64, len(timeGroups))}
}

// Answered counts one answer from a server.
func (m *Metrics) Answered(server *Server, status int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.servers[[2]string{server.URL.Host, fmt.Sprint(status)}]++
}

// Failed counts one time that a server gave no answer at all.
func (m *Metrics) Failed(server *Server) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failed[server.URL.Host]++
}

// Limited counts one request that was refused because the visitor asked too often.
func (m *Metrics) Limited() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.limited++
}

// Watch measures every request from start to finish, as the visitor sees it.
func (m *Metrics) Watch(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, watched := time.Now(), &watchedAnswer{ResponseWriter: w, status: http.StatusOK}
		defer func() { m.finished(watched.status, time.Since(start)) }()
		next.ServeHTTP(watched, r)
	})
}

// finished saves the result of one request.
func (m *Metrics) finished(status int, took time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.visitors[status]++
	m.count++
	m.seconds += took.Seconds()
	for i, limit := range timeGroups {
		if took.Seconds() <= limit {
			m.groups[i]++
		}
	}
}

// Write prints all counts in the text form that Prometheus reads.
func (m *Metrics) Write(w io.Writer, pool *Pool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	fmt.Fprintln(w, "# TYPE lb_requests_total counter")
	for _, status := range slices.Sorted(maps.Keys(m.visitors)) {
		fmt.Fprintf(w, "lb_requests_total{code=\"%d\"} %d\n", status, m.visitors[status])
	}
	fmt.Fprintln(w, "# TYPE lb_server_answers_total counter")
	for key, n := range m.servers {
		fmt.Fprintf(w, "lb_server_answers_total{server=%q,code=%q} %d\n", key[0], key[1], n)
	}
	fmt.Fprintln(w, "# TYPE lb_server_failures_total counter\n# TYPE lb_server_up gauge")
	for _, server := range pool.servers {
		up := 0
		if server.Working() {
			up = 1
		}
		fmt.Fprintf(w, "lb_server_failures_total{server=%q} %d\nlb_server_up{server=%q} %d\n", server.URL.Host, m.failed[server.URL.Host], server.URL.Host, up)
	}
	fmt.Fprintf(w, "# TYPE lb_limited_total counter\nlb_limited_total %d\n", m.limited)
	fmt.Fprintln(w, "# TYPE lb_request_seconds histogram")
	for i, limit := range timeGroups {
		fmt.Fprintf(w, "lb_request_seconds_bucket{le=\"%g\"} %d\n", limit, m.groups[i])
	}
	fmt.Fprintf(w, "lb_request_seconds_bucket{le=\"+Inf\"} %d\nlb_request_seconds_sum %g\nlb_request_seconds_count %d\n", m.count, m.seconds, m.count)
}

// watchedAnswer passes the answer to the visitor and remembers its status code.
type watchedAnswer struct {
	http.ResponseWriter
	status int
}

// WriteHeader notes the status code, then sends it as normal.
// Codes from 100 to 199 are only small notes on the way, except 101, which is the final answer for WebSockets.
func (a *watchedAnswer) WriteHeader(status int) {
	if status >= 200 || status == http.StatusSwitchingProtocols {
		a.status = status
	}
	a.ResponseWriter.WriteHeader(status)
}

// Unwrap lets Go reach the original, so streaming and WebSockets keep working through our wrapper.
func (a *watchedAnswer) Unwrap() http.ResponseWriter { return a.ResponseWriter }
