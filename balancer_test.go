package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// startServer runs a pretend server that answers with its name.
func startServer(t *testing.T, name string) *httptest.Server {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "%s %s %s", name, r.Method, body)
	}))
	t.Cleanup(server.Close)
	return server
}

// deadAddress gives an address where nothing is running.
func deadAddress(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return "http://" + l.Addr().String()
}

// startBalancer runs a load balancer in front of these addresses. It believes all of them work.
func startBalancer(t *testing.T, addresses ...string) (*httptest.Server, *Pool, *Metrics) {
	pool, err := NewPool(addresses)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range pool.servers {
		s.SetWorking(true, "test")
	}
	metrics := NewMetrics()
	front := httptest.NewServer(metrics.Watch(NewBalancer(pool, metrics)))
	t.Cleanup(front.Close)
	return front, pool, metrics
}

// send asks for a page and returns the status code and the text.
func send(t *testing.T, method, url, body string) (int, string) {
	request, _ := http.NewRequest(method, url, strings.NewReader(body))
	answer, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer answer.Body.Close()
	text, _ := io.ReadAll(answer.Body)
	return answer.StatusCode, string(text)
}

// Visitors are shared equally, even when many arrive at the same moment.
func TestWorkIsSharedEqually(t *testing.T) {
	front, _, metrics := startBalancer(t, startServer(t, "a").URL, startServer(t, "b").URL, startServer(t, "c").URL)
	var all sync.WaitGroup
	for range 30 {
		all.Go(func() {
			for range 10 {
				answer, err := http.Get(front.URL)
				if err != nil {
					t.Error(err)
					return
				}
				answer.Body.Close()
			}
		})
	}
	all.Wait()
	if len(metrics.servers) != 3 {
		t.Fatalf("only %d servers were used", len(metrics.servers))
	}
	for key, n := range metrics.servers {
		if n != 100 {
			t.Errorf("%v got %d requests, not 100", key, n)
		}
	}
}

// When one server is broken, the others share its work equally.
func TestTurnsSkipBrokenServers(t *testing.T) {
	pool, _ := NewPool([]string{"http://a", "http://b", "http://c"})
	pool.servers[0].SetWorking(true, "test")
	pool.servers[2].SetWorking(true, "test")
	count := map[string]int{}
	for range 100 {
		count[pool.Next(nil).URL.Host]++
	}
	if count["a"] != 50 || count["c"] != 50 {
		t.Error(count)
	}
}

// A server that just died: the visitor still gets an answer, uploads included, and the server is marked down.
func TestDeadServerIsHidden(t *testing.T) {
	for _, method := range []string{"GET", "POST"} {
		front, pool, _ := startBalancer(t, deadAddress(t), startServer(t, "good").URL)
		status, text := send(t, method, front.URL, "my upload")
		if status != 200 || text != "good "+method+" my upload" {
			t.Errorf("%s: %d %q", method, status, text)
		}
		if pool.servers[0].Working() {
			t.Error("the dead server still counts as working")
		}
	}
}

// A server takes the request and then breaks. A page may be asked for again, but a payment must never be sent twice.
func TestPaymentIsNotSentTwice(t *testing.T) {
	var arrived atomic.Int32
	breaks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.ReadAll(r.Body)
		arrived.Add(1)
		panic(http.ErrAbortHandler) // cut the connection without an answer
	}))
	defer breaks.Close()
	for _, c := range []struct {
		method, body string
		status       int
	}{{"POST", "pay $50", 502}, {"POST", "", 502}, {"GET", "", 200}} {
		var second atomic.Int32
		good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { second.Add(1) }))
		front, _, _ := startBalancer(t, breaks.URL, good.URL)
		status, _ := send(t, c.method, front.URL, c.body)
		if status != c.status || (c.method == "POST" && second.Load() != 0) {
			t.Errorf("%s %q: got %d, and the second server got %d requests", c.method, c.body, status, second.Load())
		}
		good.Close()
	}
	if arrived.Load() != 3 {
		t.Errorf("the broken server got %d requests, not 3", arrived.Load())
	}
}

// With no working server the visitor gets 503, and our addresses are not shown.
func TestNoServers(t *testing.T) {
	front, pool, _ := startBalancer(t, deadAddress(t))
	if status, text := send(t, "GET", front.URL, ""); status != 502 || strings.Contains(text, "127.0.0.1") {
		t.Error(status, text)
	}
	if status, _ := send(t, "GET", front.URL, ""); status != 503 || len(pool.Working()) != 0 {
		t.Error("second visitor got", status)
	}
}

// The server learns the visitor's real address, and a faked one is thrown away. Paths arrive exactly as sent.
func TestServerSeesTheVisitor(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, r.Header.Get("X-Forwarded-For"), " ", r.RequestURI)
	}))
	defer server.Close()
	front, _, _ := startBalancer(t, server.URL)
	request, _ := http.NewRequest("GET", front.URL+"/a%2Fb?q=1&r=x+y", nil)
	request.Header.Set("X-Forwarded-For", "6.6.6.6")
	answer, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer answer.Body.Close()
	if text, _ := io.ReadAll(answer.Body); string(text) != "127.0.0.1 /a%2Fb?q=1&r=x+y" {
		t.Errorf("%s", text)
	}
}

// A visitor who leaves early is not the server's fault.
func TestVisitorLeaves(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer slow.Close()
	front, pool, metrics := startBalancer(t, slow.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	request, _ := http.NewRequestWithContext(ctx, "GET", front.URL, nil)
	if _, err := http.DefaultClient.Do(request); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	metrics.mu.Lock()
	defer metrics.mu.Unlock()
	if !pool.servers[0].Working() || len(metrics.failed) != 0 {
		t.Error("the server was blamed")
	}
}

// The health check notices a server that breaks, and one that recovers.
func TestHealthCheck(t *testing.T) {
	var healthy atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" || !healthy.Load() {
			w.WriteHeader(500)
		}
	}))
	defer server.Close()
	pool, _ := NewPool([]string{server.URL, deadAddress(t)})
	checker := NewHealthChecker(pool, "/healthz", time.Second)
	for _, want := range []bool{false, true, false, true} {
		healthy.Store(want)
		checker.CheckAll(context.Background())
		if pool.servers[0].Working() != want || pool.servers[1].Working() {
			t.Errorf("wanted %v", want)
		}
	}
}

// A visitor may send a short rush, then one request each time a coin comes back. Other visitors are not affected.
func TestLimiter(t *testing.T) {
	clock := time.Now()
	l := NewLimiter(2, 3) // 2 coins a second, 3 fit in the bucket
	l.now = func() time.Time { return clock }
	for i, want := range []bool{true, true, true, false} {
		if got, _ := l.Allow("ana"); got != want {
			t.Errorf("request %d: %v", i+1, got)
		}
	}
	if ok, _ := l.Allow("ben"); !ok {
		t.Error("Ben was stopped because of Ana")
	}
	if _, wait := l.Allow("ana"); wait != 500*time.Millisecond {
		t.Error("wait", wait)
	}
	clock = clock.Add(500 * time.Millisecond)
	if ok, _ := l.Allow("ana"); !ok {
		t.Error("the coin did not come back")
	}
	clock = clock.Add(time.Hour)
	l.forgetIdle()
	if len(l.buckets) != 0 {
		t.Error("idle visitors are still remembered")
	}
}

// Someone over the limit gets 429 and is told when to come back. The numbers page shows it.
func TestTooManyRequests(t *testing.T) {
	metrics := NewMetrics()
	pool, _ := NewPool([]string{"http://a"})
	page := metrics.Watch(NewLimiter(1, 1).Protect(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}), metrics))
	for _, want := range []int{200, 429} {
		w := httptest.NewRecorder()
		page.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if w.Code != want || (want == 429 && w.Header().Get("Retry-After") != "1") {
			t.Error(w.Code, w.Header())
		}
	}
	var text strings.Builder
	metrics.Write(&text, pool)
	for _, line := range []string{`lb_requests_total{code="429"} 1`, "lb_limited_total 1", `lb_server_up{server="a"} 0`, "lb_request_seconds_count 2"} {
		if !strings.Contains(text.String(), line+"\n") {
			t.Errorf("missing %s in\n%s", line, text.String())
		}
	}
}

// Mistakes in the settings are found at the start.
func TestSettings(t *testing.T) {
	if _, err := LoadConfig("config.json"); err != nil {
		t.Error(err)
	}
	for _, address := range []string{"localhost:9001", "ftp://a", "http://", "http://a/path"} {
		if _, err := NewPool([]string{address}); err == nil {
			t.Errorf("%s was accepted", address)
		}
	}
}
