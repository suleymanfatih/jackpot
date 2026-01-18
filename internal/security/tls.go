package security

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"time"
)

// EnsureSelfSignedTLS creates a self-signed cert+key if missing and returns
// the sha256 fingerprint (base64 of raw hash bytes) of the DER certificate.
func EnsureSelfSignedTLS(certPath, keyPath string) (string, error) {
	certDER, err := os.ReadFile(certPath)
	if err == nil {
		// It's PEM; parse to compute fingerprint.
		block, _ := pem.Decode(certDER)
		if block == nil || block.Type != "CERTIFICATE" {
			return "", errors.New("invalid cert pem")
		}
		sum := sha256.Sum256(block.Bytes)
		return base64.StdEncoding.EncodeToString(sum[:]), nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}

	priv, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		return "", err
	}

	now := time.Now()
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(now.UnixNano()),
		Subject: pkix.Name{
			Organization: []string{"jackpot"},
			CommonName:   "jackpotd", // IP-SAN can be added later
		},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}

	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		return "", err
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(priv)})

	if err := os.WriteFile(certPath, certPEM, 0o644); err != nil {
		return "", err
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		return "", err
	}

	sum := sha256.Sum256(der)
	return base64.StdEncoding.EncodeToString(sum[:]), nil
}
