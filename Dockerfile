# Builds two containers: the load balancer and the demo server.

# First, a big container with Go turns the code into two programs.
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY *.go ./
COPY cmd cmd
# CGO_ENABLED=0 makes programs that need nothing else, so they run in an empty container.
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/load-balancer . \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/demo-server ./cmd/demo-server

# Then only the finished program is copied into an empty one. No shell or tools means little to attack.
FROM scratch AS demo
COPY --from=build /out/demo-server /demo-server
USER 10001
ENTRYPOINT ["/demo-server", "-listen", ":9001"]

FROM scratch AS balancer
COPY --from=build /out/load-balancer /load-balancer
USER 10001
EXPOSE 8080 9090
ENTRYPOINT ["/load-balancer", "-config", "/config/config.json"]
