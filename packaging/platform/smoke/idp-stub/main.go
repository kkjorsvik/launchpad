// Command idp-stub is a THROWAWAY test double for an OIDC identity provider.
// It exists only for packaging/platform/scripts/smoke-test.sh. It generates a
// fresh RSA key at start, serves the public JWKS, and mints short-lived access
// tokens on request. It must never be deployed or reachable beyond loopback.
package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"log"
	"math/big"
	"net/http"
	"os"
	"time"
)

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func main() {
	issuer, clientID := os.Getenv("STUB_ISSUER"), os.Getenv("STUB_CLIENT_ID")
	if issuer == "" || clientID == "" {
		log.Fatal("STUB_ISSUER and STUB_CLIENT_ID are required")
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "use": "sig", "alg": "RS256", "kid": "smoke",
			"n": b64(key.N.Bytes()), "e": b64(big.NewInt(int64(key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("GET /userinfo", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "stub", http.StatusNotImplemented) })
	mux.HandleFunc("GET /mint", func(w http.ResponseWriter, r *http.Request) {
		subject := r.URL.Query().Get("sub")
		if subject == "" {
			http.Error(w, "sub required", http.StatusBadRequest)
			return
		}
		now := time.Now().Unix()
		header, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": "smoke"})
		claims, _ := json.Marshal(map[string]any{"iss": issuer, "sub": subject, "client_id": clientID, "iat": now, "exp": now + 300})
		signing := b64(header) + "." + b64(claims)
		digest := sha256.Sum256([]byte(signing))
		signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
		if err != nil {
			http.Error(w, "sign", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(signing + "." + b64(signature)))
	})
	log.Fatal((&http.Server{Addr: "127.0.0.1:9000", Handler: mux, ReadHeaderTimeout: 5 * time.Second}).ListenAndServe())
}
