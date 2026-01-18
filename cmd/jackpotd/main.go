package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"flag"
	"log"
	"net/http"
	"os"

	"jackpot/internal/security"
	"jackpot/internal/server"
)

func main() {
	var (
		listenAddr  = flag.String("listen", ":443", "listen address")
		dbPath      = flag.String("db", "data/jackpot.db", "sqlite db path")
		tlsCertPath = flag.String("tls-cert", "keys/server.crt", "tls cert path")
		tlsKeyPath  = flag.String("tls-key", "keys/server.key", "tls key path")
		edKeyPath   = flag.String("ed25519-key", "keys/server_ed25519", "ed25519 private key path")
	)
	flag.Parse()

	if err := os.MkdirAll("data", 0o755); err != nil {
		log.Fatalf("mkdir data: %v", err)
	}
	if err := os.MkdirAll("keys", 0o700); err != nil {
		log.Fatalf("mkdir keys: %v", err)
	}

	certFP, err := security.EnsureSelfSignedTLS(*tlsCertPath, *tlsKeyPath)
	if err != nil {
		log.Fatalf("tls init: %v", err)
	}
	log.Printf("TLS cert sha256 fingerprint (pin): %s", certFP)

	ed, err := security.LoadOrCreateEd25519(*edKeyPath)
	if err != nil {
		log.Fatalf("ed25519 init: %v", err)
	}
	pub := ed25519.PrivateKey(ed).Public().(ed25519.PublicKey)
	log.Printf("Server Ed25519 public key (base64): %s", base64.StdEncoding.EncodeToString(pub))

	h, err := server.NewHub(*dbPath, ed)
	if err != nil {
		log.Fatalf("hub init: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/ws", h.WSHandler)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	srv := &http.Server{
		Addr:    *listenAddr,
		Handler: server.LogRequests(mux),
	}

	log.Printf("Listening on https://%s", *listenAddr)
	log.Fatal(srv.ListenAndServeTLS(*tlsCertPath, *tlsKeyPath))
}
