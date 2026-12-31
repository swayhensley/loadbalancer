package main

import (
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"sync/atomic"
	"time"
)

var errNoServers = errors.New("no working servers")

// Balancer picks a server for each request, and tries another one when that server can't be reached.
type Balancer struct {
	pool      *Pool
	metrics   *Metrics
	transport http.RoundTripper // Go's part that really sends a request and keeps connections open for the next one
}

// NewBalancer returns the handler that passes visitors on.
// Go's ReverseProxy copies the request and the answer correctly, including streaming and WebSockets.
// Our own part is RoundTrip below: which server gets the request, and what to do when that fails.
func NewBalancer(pool *Pool, metrics *Metrics) http.Handler {
	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 2 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConns:          1000,
		MaxIdleConnsPerHost:   200, // Go's default is 2, which would open a new connection for nearly every request
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second, // a server that never answers must not hold a visitor for ever
	}
	return &httputil.ReverseProxy{
		// Tell the server who the visitor really is. Otherwise every request seems to come from us.
		// Any X-Forwarded-For the visitor sent is dropped first, because anyone can fake it.
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetXForwarded()
			r.Out.Host = r.In.Host
			// The real address is filled in by RoundTrip. ReverseProxy only needs something valid here.
			r.Out.URL.Scheme, r.Out.URL.Host = "http", "chosen-later"
		},
		Transport:    &Balancer{pool: pool, metrics: metrics, transport: transport},
		ErrorHandler: sayWhatWentWrong,
	}
}

// RoundTrip sends one request to a server and returns its answer. This is the heart of the load balancer.
func (b *Balancer) RoundTrip(request *http.Request) (*http.Response, error) {
	tried := map[*Server]bool{}
	var body *watchedBody
	if request.Body != nil {
		body = &watchedBody{ReadCloser: request.Body}
	}
	lastError := errNoServers
	for {
		server := b.pool.Next(tried)
		if server == nil {
			return nil, lastError
		}
		tried[server] = true

		out := request.Clone(request.Context())
		out.URL.Scheme, out.URL.Host = server.URL.Scheme, server.URL.Host
		if body != nil {
			out.Body = body
		}
		answer, err := b.transport.RoundTrip(out)
		if err == nil {
			b.metrics.Answered(server, answer.StatusCode)
			return answer, nil // even a 500: the server did answer, and that is for the visitor to see
		}
		if request.Context().Err() != nil {
			return nil, err // the visitor left, so the server did nothing wrong
		}
		lastError = err
		b.metrics.Failed(server)
		if neverConnected(err) {
			server.SetWorking(false, err.Error()) // don't wait for the next health check
		}
		if !safeToRepeat(request, body, err) {
			return nil, err
		}
	}
}

// safeToRepeat decides whether another server may get the same request.
// Sending "pay $50" twice is worse than showing an error. So we repeat only when the first server
// never got it, or when the request only reads something and changes nothing.
func safeToRepeat(request *http.Request, body *watchedBody, err error) bool {
	if body != nil && body.used.Load() {
		return false // part of the upload is already gone
	}
	onlyReads := request.Method == http.MethodGet || request.Method == http.MethodHead
	return neverConnected(err) || onlyReads
}

// neverConnected is true when we could not even open a connection to the server.
func neverConnected(err error) bool {
	var problem *net.OpError
	return errors.As(err, &problem) && problem.Op == "dial"
}

// watchedBody is an upload that remembers whether anyone started reading it.
type watchedBody struct {
	io.ReadCloser
	used atomic.Bool
}

// Read notes that the upload was used, then reads as normal.
func (b *watchedBody) Read(p []byte) (int, error) {
	b.used.Store(true)
	return b.ReadCloser.Read(p)
}

// Close does nothing on purpose. Go closes the upload after a failed try, but the next server still needs it.
// The web server closes the real one when the request is over.
func (b *watchedBody) Close() error { return nil }

// sayWhatWentWrong answers the visitor when no server could. Details go to our log, never to the visitor.
func sayWhatWentWrong(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() != nil {
		w.WriteHeader(499) // the visitor left; nobody reads this, but the numbers stay right
		return
	}
	log.Printf("%s %s failed: %v", r.Method, r.URL.Path, err)
	if errors.Is(err, errNoServers) {
		http.Error(w, "No server is available. Please try again soon.", http.StatusServiceUnavailable)
		return
	}
	http.Error(w, "The server did not answer.", http.StatusBadGateway)
}
