# Load balancer

A small load balancer written in Go, using only Go's standard library. Visitors come to one address, and it shares them between several servers.

- **Takes turns** between the working servers (round robin)
- **Notices failures**: checks every server every 2 seconds, and stops using one the moment it can't be reached
- **Tries another server** when that is safe, and never sends a payment twice
- **Limits** how fast one visitor can ask (token bucket, for each IP address)
- **Shows what happens** on a Grafana dashboard, through Prometheus
- **Stops politely**: finishes the running requests first
- Runs with Docker Compose or on Kubernetes

New here? Read [GUIDE.md](GUIDE.md): it explains every part in plain words.

## Try it on your computer

You need [Go](https://go.dev/dl/). Open four terminals in this folder:

```powershell
go run ./cmd/demo-server -listen localhost:9001 -name server-1
go run ./cmd/demo-server -listen localhost:9002 -name server-2
go run ./cmd/demo-server -listen localhost:9003 -name server-3
go run .
```

Open http://localhost:8080 and refresh: a different server answers each time. Press Ctrl+C in one server's terminal and keep refreshing. The site keeps working.

The numbers are on http://localhost:9090/metrics.

## Other ways to run it

- Docker, with the dashboard on http://localhost:3000: `docker compose up --build`
- Kubernetes: see the `kubernetes` job in `.github/workflows/check.yml`

## Test it

`go test ./...` runs the tests. `go run ./cmd/loadtest -visitors 50 -for 10s` measures speed. Set `requests_per_second` to 0 in `config.json` first, or the limiter will stop it.

Measured on a Windows laptop with 50 visitors at once, and the visitors, the load balancer and all three servers on that same laptop: 6,500 to 7,600 requests per second, with 95% answered within 14 ms. One server was stopped in the middle of an 8-second test, and all 44,808 requests still got a good answer.

## What it doesn't do

It has no HTTPS of its own, no "sticky" visitors, and each copy counts its limits alone. For a real company site, use Nginx, Envoy or a cloud load balancer. This project is for understanding how those work.
