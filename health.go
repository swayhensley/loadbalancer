package main

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// HealthChecker asks every server "are you OK?" again and again.
type HealthChecker struct {
	pool   *Pool
	path   string
	every  time.Duration
	client *http.Client
}

// NewHealthChecker prepares the checker. A server that takes more than 2 seconds to answer counts as down.
func NewHealthChecker(pool *Pool, path string, every time.Duration) *HealthChecker {
	client := &http.Client{
		Timeout: 2 * time.Second,
		// Don't follow a redirect: only the server's own answer counts.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &HealthChecker{pool: pool, path: path, every: every, client: client}
}

// Run checks everyone on a timer until the program stops.
func (h *HealthChecker) Run(ctx context.Context) {
	timer := time.NewTicker(h.every)
	defer timer.Stop()
	for {
		select { // wait for whichever happens first
		case <-ctx.Done():
			return
		case <-timer.C:
			h.CheckAll(ctx)
		}
	}
}

// CheckAll asks all servers at the same time, so one slow server doesn't delay news about the others.
func (h *HealthChecker) CheckAll(ctx context.Context) {
	var all sync.WaitGroup
	for _, server := range h.pool.servers {
		all.Go(func() {
			err := h.check(ctx, server)
			if ctx.Err() != nil {
				return // we are stopping, so this says nothing about the server
			}
			if err != nil {
				server.SetWorking(false, err.Error())
			} else {
				server.SetWorking(true, "health check passed")
			}
		})
	}
	all.Wait()
}

// check asks one server for its health page. Only the answer 200 means it works.
func (h *HealthChecker) check(ctx context.Context, server *Server) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL.JoinPath(h.path).String(), nil)
	if err != nil {
		return err
	}
	answer, err := h.client.Do(request)
	if err != nil {
		return err
	}
	defer answer.Body.Close()
	if answer.StatusCode != http.StatusOK {
		return fmt.Errorf("health check answered %d", answer.StatusCode)
	}
	return nil
}
