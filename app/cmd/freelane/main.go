// Command freelane is the rewrite's server frame: it listens and serves the
// gateway surface over an empty lane registry. Lane config, the store, auth
// and the SaaS modules land in later slices.
package main

import (
	"flag"
	"log"
	"net/http"

	"freelane/app/internal/gateway"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:3457", "listen address")
	flag.Parse()

	reg := gateway.New()
	log.Printf("freelane listening on http://%s", *addr)
	if err := http.ListenAndServe(*addr, gateway.NewServer(reg).Handler()); err != nil {
		log.Fatalf("listen: %v", err)
	}
}
