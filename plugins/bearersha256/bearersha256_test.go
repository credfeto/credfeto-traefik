package bearersha256

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// newToken makes a random token for this test run only, the way the README
// tells Mark to (32 random bytes as hex), and returns it with its hash.
func newToken(t *testing.T) (string, string) {
	t.Helper()
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		t.Fatalf("rand: %v", err)
	}
	token := hex.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))

	return token, hex.EncodeToString(sum[:])
}

type result struct {
	status        int
	reachedNext   bool
	forwardedAuth string
}

func serve(t *testing.T, config *Config, header []string) result {
	t.Helper()
	res := result{}
	next := http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		res.reachedNext = true
		res.forwardedAuth = req.Header.Get("Authorization")
		rw.WriteHeader(http.StatusOK)
	})

	handler, err := New(context.Background(), next, config, "test")
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://memory.example/dev/mcp", nil)
	for _, value := range header {
		req.Header.Add("Authorization", value)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	res.status = recorder.Code

	return res
}

func TestRightTokenPasses(t *testing.T) {
	token, hash := newToken(t)
	res := serve(t, &Config{TokensSha256: []string{hash}, RemoveHeader: true}, []string{"Bearer " + token})
	if res.status != http.StatusOK || !res.reachedNext {
		t.Fatalf("right token: status %d, reached backend %v", res.status, res.reachedNext)
	}
	if res.forwardedAuth != "" {
		t.Fatalf("removeHeader true still forwarded the Authorization header")
	}
}

func TestRightTokenKeepsHeaderWhenAsked(t *testing.T) {
	token, hash := newToken(t)
	res := serve(t, &Config{TokensSha256: []string{hash}, RemoveHeader: false}, []string{"Bearer " + token})
	if res.status != http.StatusOK || res.forwardedAuth != "Bearer "+token {
		t.Fatalf("removeHeader false: status %d, header kept %v", res.status, res.forwardedAuth != "")
	}
}

func TestSchemeIsCaseInsensitive(t *testing.T) {
	token, hash := newToken(t)
	res := serve(t, &Config{TokensSha256: []string{hash}}, []string{"bearer " + token})
	if res.status != http.StatusOK {
		t.Fatalf("lower-case scheme: status %d", res.status)
	}
}

func TestAnyListedHashPasses(t *testing.T) {
	_, first := newToken(t)
	token, second := newToken(t)
	res := serve(t, &Config{TokensSha256: []string{first, second}}, []string{"Bearer " + token})
	if res.status != http.StatusOK {
		t.Fatalf("second listed hash: status %d", res.status)
	}
}

func TestFailures(t *testing.T) {
	token, hash := newToken(t)
	other, _ := newToken(t)
	cases := map[string][]string{
		"no header":            nil,
		"wrong token":          {"Bearer " + other},
		"empty bearer":         {"Bearer "},
		"no scheme":            {token},
		"basic scheme":         {"Basic " + token},
		"hash as token":        {"Bearer " + hash},
		"token with suffix":    {"Bearer " + token + "x"},
		"token prefix only":    {"Bearer " + token[:32]},
		"upper-case token":     {"Bearer " + strings.ToUpper(token)},
		"two headers":          {"Bearer " + token, "Bearer " + token},
		"token then wrong one": {"Bearer " + token, "Bearer " + other},
	}
	for name, header := range cases {
		res := serve(t, &Config{TokensSha256: []string{hash}}, header)
		if res.status != http.StatusForbidden || res.reachedNext {
			t.Errorf("%s: status %d, reached backend %v; want 403", name, res.status, res.reachedNext)
		}
	}
}

func TestBadConfigIsRefused(t *testing.T) {
	token, hash := newToken(t)
	next := http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(http.StatusOK) })
	cases := map[string]*Config{
		"nil":         nil,
		"empty list":  {TokensSha256: []string{}},
		"empty value": {TokensSha256: []string{""}},
		"upper case":  {TokensSha256: []string{strings.ToUpper(hash)}},
		"too short":   {TokensSha256: []string{hash[:63]}},
		"not hex":     {TokensSha256: []string{"z" + hash[1:]}},
		"plain token": {TokensSha256: []string{token + "-"}},
	}
	for name, config := range cases {
		_, err := New(context.Background(), next, config, "test")
		if err == nil {
			t.Errorf("%s: New accepted it", name)
			continue
		}
		if strings.Contains(err.Error(), hash[:16]) || strings.Contains(err.Error(), token[:16]) {
			t.Errorf("%s: the error message carries the configured value", name)
		}
	}
}

func TestDefaultConfigRemovesHeader(t *testing.T) {
	if !CreateConfig().RemoveHeader {
		t.Fatal("removeHeader should default to true")
	}
}
