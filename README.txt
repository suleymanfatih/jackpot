jackpot: terminal slot + chat (MVP)

This repo contains:
- cmd/jackpotd : server (WebSocket + SQLite + TLS + server Ed25519 challenge)
- cmd/jackpot  : client (tview TUI + TLS pin + server Ed25519 pin)

IMPORTANT: Before building the client for real users, you must set pins:
- internal/client/config.go : DefaultServerAddr, PinnedTLSCertFingerprintB64, PinnedEd25519PublicKeyB64

Server startup prints:
- TLS cert sha256 fingerprint (pin)
- Server Ed25519 public key (base64)

Docker (on Raspberry Pi):
- docker compose up --build

Client commands:
- /spin, /rank, /balance, /nick <name>
