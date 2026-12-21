// Package bearersha256 is a Traefik middleware plugin that checks an
// "Authorization: Bearer <token>" header against SHA-256 hashes of the
// allowed tokens, so the proxy never holds a usable token.
//
// Traefik loads it from source with Yaegi (experimental.localPlugins), so it
// only uses the standard library.
package bearersha256

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// Config is the middleware's configuration in the dynamic config.
type Config struct {
	// TokensSha256 lists the lower-case hex SHA-256 of each allowed token.
	TokensSha256 []string `json:"tokensSha256,omitempty"`
	// RemoveHeader drops the Authorization header before the request is
	// forwarded, once the token has matched.
	RemoveHeader bool `json:"removeHeader,omitempty"`
}

// CreateConfig returns the default configuration.
func CreateConfig() *Config {
	return &Config{
		TokensSha256: []string{},
		RemoveHeader: true,
	}
}

// BearerSha256 is the middleware handler.
type BearerSha256 struct {
	next         http.Handler
	name         string
	hashes       [][]byte
	removeHeader bool
}

const authorizationHeader = "Authorization"

// New validates the configuration and builds the handler. An invalid
// configuration is an error, so Traefik never serves the route open.
func New(_ context.Context, next http.Handler, config *Config, name string) (http.Handler, error) {
	if config == nil || len(config.TokensSha256) == 0 {
		return nil, errors.New("bearer-sha256: tokensSha256 must list at least one hash")
	}

	hashes := make([][]byte, 0, len(config.TokensSha256))
	for index, value := range config.TokensSha256 {
		decoded, err := decodeHash(value)
		if err != nil {
			// The value itself is never put in the error.
			return nil, fmt.Errorf("bearer-sha256: tokensSha256[%d] %s", index, err.Error())
		}
		hashes = append(hashes, decoded)
	}

	return &BearerSha256{
		next:         next,
		name:         name,
		hashes:       hashes,
		removeHeader: config.RemoveHeader,
	}, nil
}

func decodeHash(value string) ([]byte, error) {
	if len(value) != sha256.Size*2 {
		return nil, errors.New("is not a 64-character hex SHA-256")
	}

	for _, c := range value {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return nil, errors.New("is not lower-case hex")
		}
	}

	return hex.DecodeString(value)
}

// bearerToken returns the token from an "Authorization: Bearer <token>"
// header, and false when there is no such header or no token in it.
func bearerToken(req *http.Request) (string, bool) {
	values := req.Header.Values(authorizationHeader)
	if len(values) != 1 {
		return "", false
	}

	scheme, token, found := strings.Cut(strings.TrimSpace(values[0]), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}

	token = strings.TrimSpace(token)
	if token == "" {
		return "", false
	}

	return token, true
}

// matches hashes the token and compares the digest with every allowed hash
// in constant time, checking all of them whatever the result.
func (b *BearerSha256) matches(token string) bool {
	digest := sha256.Sum256([]byte(token))
	found := 0
	for _, hash := range b.hashes {
		found |= subtle.ConstantTimeCompare(digest[:], hash)
	}

	return found == 1
}

func (b *BearerSha256) ServeHTTP(rw http.ResponseWriter, req *http.Request) {
	token, ok := bearerToken(req)
	if !ok || !b.matches(token) {
		rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
		rw.WriteHeader(http.StatusForbidden)
		_, _ = rw.Write([]byte("Forbidden\n"))
		return
	}

	if b.removeHeader {
		req.Header.Del(authorizationHeader)
	}

	b.next.ServeHTTP(rw, req)
}
