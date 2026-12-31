// Measures speed: many pretend visitors ask for the same page again and again, for a few seconds.
// Only use it on your own servers.
package main

import (
	"flag"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sync"
	"time"
)

// result is what one pretend visitor measured.
type result struct {
	times []time.Duration
	codes map[int]int // 0 means no answer
}

// main starts the visitors, waits for them, and prints the numbers.
func main() {
	url := flag.String("url", "http://localhost:8080/", "the page to ask for")
	visitors := flag.Int("visitors", 50, "how many visitors at the same time")
	length := flag.Duration("for", 10*time.Second, "how long to test")
	flag.Parse()

	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: *visitors}}
	results, end := make([]result, *visitors), time.Now().Add(*length)
	start := time.Now()
	var all sync.WaitGroup
	for i := range results {
		all.Go(func() { results[i] = visit(client, *url, end) })
	}
	all.Wait()
	took := time.Since(start).Seconds()

	var times []time.Duration
	codes := map[int]int{}
	for _, r := range results {
		times = append(times, r.times...)
		for code, n := range r.codes {
			codes[code] += n
		}
	}
	if len(times) == 0 {
		fmt.Println("no answers at all")
		return
	}
	slices.Sort(times)
	// "95%" means: 95 of every 100 requests were at least this fast. An average would hide the slow ones.
	at := func(part float64) time.Duration {
		return times[int(float64(len(times)-1)*part)].Round(10 * time.Microsecond)
	}
	fmt.Printf("%.0f requests per second\nhalf within %v, 95%% within %v, 99%% within %v\nanswers by code: %v\n",
		float64(len(times))/took, at(0.5), at(0.95), at(0.99), codes)
}

// visit is one pretend visitor: ask, wait for the answer, ask again.
func visit(client *http.Client, url string, end time.Time) result {
	r := result{codes: map[int]int{}}
	for time.Now().Before(end) {
		start := time.Now()
		answer, err := client.Get(url)
		if err != nil {
			r.codes[0]++
			continue
		}
		io.Copy(io.Discard, answer.Body) // read it all, so the connection can be used again
		answer.Body.Close()
		r.times = append(r.times, time.Since(start))
		r.codes[answer.StatusCode]++
	}
	return r
}
