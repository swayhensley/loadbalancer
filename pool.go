package main

import (
	"fmt"
	"log"
	"net/url"
	"sync/atomic"
)

// Server is one of the servers that do the real work.
type Server struct {
	URL *url.URL
	// Many requests read this at the same moment while the health check changes it.
	// "atomic" makes that safe without anyone having to wait.
	working atomic.Bool
}

// Working says whether the server may get visitors.
func (s *Server) Working() bool { return s.working.Load() }

// SetWorking changes that, and writes a log line only when something really changed.
func (s *Server) SetWorking(works bool, why string) {
	if s.working.Swap(works) != works {
		log.Printf("%s is now %s (%s)", s.URL.Host, map[bool]string{true: "UP", false: "DOWN"}[works], why)
	}
}

// Pool is the list of all servers, and remembers whose turn it is.
type Pool struct {
	servers []*Server
	turn    atomic.Uint64
}

// NewPool turns the addresses from the settings into servers. They count as down until the first health check.
func NewPool(addresses []string) (*Pool, error) {
	pool := &Pool{}
	for _, address := range addresses {
		u, err := url.Parse(address)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || (u.Path != "" && u.Path != "/") {
			return nil, fmt.Errorf("%q is not a server address such as http://localhost:9001", address)
		}
		pool.servers = append(pool.servers, &Server{URL: u})
	}
	return pool, nil
}

// Working lists the servers that may get visitors now.
func (p *Pool) Working() []*Server {
	var list []*Server
	for _, server := range p.servers {
		if server.Working() {
			list = append(list, server)
		}
	}
	return list
}

// Next picks a server by taking turns: 1, 2, 3, 1, 2, 3... This is called "round robin".
// It takes turns among the working servers only. If we took turns among all of them and stepped over
// a broken one, the server after it would get its visitors too, and do double work.
// "tried" holds servers that already failed for this request. It returns nil when none is left.
func (p *Pool) Next(tried map[*Server]bool) *Server {
	var choices []*Server
	for _, server := range p.Working() {
		if !tried[server] {
			choices = append(choices, server)
		}
	}
	if len(choices) == 0 {
		return nil
	}
	// Add(1) gives every request its own number, even when thousands arrive together.
	return choices[(p.turn.Add(1)-1)%uint64(len(choices))]
}
