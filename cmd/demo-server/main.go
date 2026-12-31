// A tiny server to try the load balancer with. Start three of them, on different ports.
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
)

// main answers every page with this server's name, so you can see who did the work.
func main() {
	host, _ := os.Hostname()
	listen := flag.String("listen", "127.0.0.1:9001", "the address to run on")
	name := flag.String("name", host, "the name to show")
	flag.Parse()
	http.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintln(w, "ok") })
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintf(w, "Hello from %s\n", *name) })
	log.Printf("%s is running on %s", *name, *listen)
	log.Fatal(http.ListenAndServe(*listen, nil))
}
