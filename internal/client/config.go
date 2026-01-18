package client

// DefaultServerAddr is compiled into the binary as requested.
// Example: wss://203.0.113.10:443/ws
const DefaultServerAddr = "wss://CHANGE_ME:443/ws"

// PinnedTLSCertFingerprintB64 is sha256(certDER) base64.
// jackpotd prints this value on startup: "TLS cert sha256 fingerprint (pin): ..."
const PinnedTLSCertFingerprintB64 = "CHANGE_ME"

// PinnedEd25519PublicKeyB64 is base64 of raw 32-byte Ed25519 public key.
// jackpotd prints this value on startup.
const PinnedEd25519PublicKeyB64 = "CHANGE_ME"
