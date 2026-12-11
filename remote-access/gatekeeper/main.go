// Command gatekeeper authorizes stores that connect to the VPS through frp
// and gates remote access per subscription.
package main

import (
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "new-token" {
		newToken()
		return
	}

	listen := flag.String("listen", envOr("GATEKEEPER_LISTEN", ":9000"), "listen address")
	clients := flag.String("clients", envOr("GATEKEEPER_CLIENTS", "/data/clients.json"), "clients file")
	domain := flag.String("domain", os.Getenv("DOMAIN"), "base domain, e.g. example.com")
	flag.Parse()

	if *domain == "" {
		log.Fatal("DOMAIN is required")
	}

	store, err := NewStore(*clients)
	if err != nil {
		log.Fatalf("load clients: %v", err)
	}

	srv := &Server{store: store, domain: strings.ToLower(strings.Trim(*domain, "."))}
	httpServer := &http.Server{
		Addr:              *listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("gatekeeper listening on %s for *.%s", *listen, srv.domain)
	log.Fatal(httpServer.ListenAndServe())
}

// newToken prints a random client token and the hash to put in clients.json.
func newToken() {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		log.Fatal(err)
	}
	token := hex.EncodeToString(buf)
	fmt.Printf("token (goes in the store's .env):      %s\n", token)
	fmt.Printf("token_sha256 (goes in clients.json):   %s\n", HashToken(token))
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
