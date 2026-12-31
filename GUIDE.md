# Understand it, and explain it in an interview

## What it is, in one minute

Think of a busy restaurant with one door and three waiters. The host at the door sends each guest to the next waiter. If a waiter goes home sick, the host stops sending guests to them. If one guest keeps ordering every second, the host asks them to slow down.

The load balancer is that host. The waiters are servers.

**Why do companies need one?**
1. One server can only handle so many visitors. With three, you can handle more.
2. Servers break. With one server, the site is down. With three and a load balancer, nobody notices.
3. You can update servers one at a time, with no closing time.

## The path of one request

```
visitor
   |
   v
metrics.go    start the stopwatch
   v
limiter.go    asking too often?  -- yes --> 429 "slow down"
   v
pool.go       whose turn is it?  -- nobody works --> 503
   v
balancer.go   pass it on  -- can't reach it --> mark it down, try the next one
   v
server 1, 2 or 3

health.go runs beside all this and asks every server "are you OK?" every 2 seconds
```

## The files, in the order to read them

| File | What it does | The idea to remember |
|---|---|---|
| `main.go` | Starts and stops everything | Graceful shutdown |
| `config.go` | Reads and checks the settings | Fail early, at the start |
| `pool.go` | The list of servers, and whose turn it is | Round robin, atomic numbers |
| `health.go` | Asks servers if they work | Active health check |
| `balancer.go` | Sends the request, tries again if that is safe | Idempotent requests |
| `limiter.go` | Slows down visitors who ask too often | Token bucket |
| `metrics.go` | Counts everything | Percentiles, not averages |

## Say this when they ask "tell me about it"

> It's a load balancer in Go, using only the standard library. It shares requests between servers in turns, checks their health every two seconds, and stops using one as soon as a connection fails. The part I find most interesting is retrying: if a server fails, I send the request to another one only when that can't do harm, so a payment is never sent twice. It also has rate limiting, Prometheus numbers, and runs on Kubernetes. When I stopped a server during a load test, no request failed.

Then stop, and let them ask. Say it in your own words. Also be ready to say honestly how you built it, including the help you had.

## Questions they may ask

**How do you choose a server?**
Round robin: take turns. It's simple, and fair when servers are equal and requests are alike. If some requests are much slower, "least connections" is better: pick the server that is least busy.

**How do you know a server is down?**
Two ways. *Active*: every 2 seconds I ask for `/healthz`. *Passive*: if a real visitor's request can't connect, I mark the server down at once instead of waiting. The health check brings it back later.

**When do you try again, and when not?**
If I never connected, the server never got the request, so trying another is safe. If I connected and then it broke, I don't know whether it did the work. For a GET that's fine, because reading twice changes nothing. That is called *idempotent*. For a POST, such as a payment, I return an error, because doing it twice is worse.

**How does the rate limiter work?**
Every visitor has a bucket of coins. A request costs one coin, and coins come back at a steady speed. So a short rush is fine, but constant hammering is not. I don't run a timer for each visitor. I work out how many coins came back since the last request.

**What happens when a thousand requests arrive together?**
Go gives every request its own *goroutine*, which is like a very light thread. The danger is two of them changing the same thing at once, called a *race*. I use an *atomic* number for the turns, because that is very quick, and a *mutex*, a lock that only one may hold, for the buckets. The GitHub check runs the tests with Go's race detector.

**Why look at 95% and not the average?**
If 99 people wait 1 ms and one waits 10 seconds, the average looks fine, but one person had a terrible time. "95% within 14 ms" shows what almost everyone really gets.

**Isn't the load balancer itself the weak point now?**
Yes, that's a *single point of failure*. So on Kubernetes I run two copies. The price is that each copy counts visitors by itself, so the limit can be up to double. To fix that, both copies would share the counts in Redis.

**Why not trust the X-Forwarded-For header?**
A visitor can write anything in it. If the limiter trusted it, someone could use a new fake address each time and never be limited. The problem: behind another proxy, everyone seems to come from one address. Then you trust the header only from that proxy.

**What do 429, 502 and 503 mean here?**
429: you asked too often. 502: a server was there but gave no good answer. 503: no server is working.

**What was slow?**
Every request goes through an extra program, so it costs time. On my laptop one server alone did about 20,000 requests a second, and through the load balancer about 7,000. Everything shared one laptop, so more servers couldn't make it faster there. A fair test needs separate machines.

**What would you do next?**
Least connections, shared limits in Redis, HTTPS, and waiting for two failed checks before calling a server down, so one lost packet doesn't matter.

## Make it yours

Reading isn't enough. Do these yourself, and you'll be able to answer nearly anything about it:

1. **Easy:** the message for a limited visitor. Change it, and run the tests.
2. **Easy:** break something on purpose. In `safeToRepeat`, return `true` always, run `go test .`, and read which test fails and why.
3. **Medium:** call a server down only after two failed checks in a row. Write the test first.
4. **Harder:** add "least connections" next to round robin. Each server needs a count of its running requests.
5. **Harder:** give servers weights, so a strong one gets twice as many visitors.

Put it on your resume after you've done at least two of these, as a personal project.
