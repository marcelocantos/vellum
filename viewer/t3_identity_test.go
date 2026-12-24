// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// T3's published test vector (docs/operations/panel-plugins.md, "Proving
// identity", in the T3 Code repo).
const (
	t3VectorSecret = "t3code-test-vector-secret-0123456789abcdef"
	t3VectorID     = "github.com/example/example"
	t3VectorURL    = "http://127.0.0.1:49152/plugins/t3"
	t3VectorNonce  = "00112233445566778899aabbccddeeff"
)

func TestT3Proof_MatchesT3sPublishedVector(t *testing.T) {
	for context, want := range map[string]string{
		t3ProofProbe:  "7b0598f367d35fadc25c5981790b2f08e694dd9ead7d96835707448dc574f627",
		t3ProofSocket: "befdf9c1832237598f0e58883c735ac32f3d7a007ce396703dc704fad011c78a",
	} {
		if got := t3Proof(t3VectorSecret, context, t3VectorID, t3VectorURL, t3VectorNonce); got != want {
			t.Errorf("%s proof %s, want %s", context, got, want)
		}
	}
}

func TestUsableT3Nonce_IsBoundedLowercaseHex(t *testing.T) {
	for nonce, want := range map[string]bool{
		t3VectorNonce:                        true,
		strings.Repeat("a", t3NonceLimit):    true,
		strings.Repeat("a", t3NonceLimit+1):  false,
		"":                                   false,
		"00112233445566778899AABBCCDDEEFF":   false,
		"0011zz":                             false,
		"00112233445566778899aabbccddeeff\n": false,
	} {
		if got := usableT3Nonce(nonce); got != want {
			t.Errorf("usableT3Nonce(%q) = %v, want %v", nonce, got, want)
		}
	}
}

func TestT3IdentityFor_AdvertisesOnlyWhatT3Connects(t *testing.T) {
	for _, tc := range []struct {
		ip   net.IP
		want bool
	}{
		{net.IPv4(127, 0, 0, 1), true},
		{net.IPv6loopback, true},
		{net.IPv4(127, 0, 0, 2), false},
		{net.IPv4zero, false},
		{net.IPv6unspecified, false},
		{net.IPv4(192, 168, 1, 5), false},
	} {
		_, err := t3IdentityFor(&net.TCPAddr{IP: tc.ip, Port: 49152})
		if (err == nil) != tc.want {
			t.Errorf("t3IdentityFor(%v): err = %v, want advertised %v", tc.ip, err, tc.want)
		}
	}
}

func TestT3Identity_RefusesHostnames(t *testing.T) {
	for _, bad := range []string{"http://localhost:9/t3", "http://example.com:9/t3"} {
		if _, err := newT3Identity(bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	for _, good := range []string{"http://127.0.0.1:9/t3", "http://[::1]:9/t3"} {
		ident, err := newT3Identity(good)
		if err != nil || len(ident.secret) != 43 {
			t.Errorf("%s: %v, secret %q", good, err, ident)
		}
	}
}

func TestT3Advertise_ManifestIsPrivateAndHoldsTheSecret(t *testing.T) {
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	addr := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 49152}
	ident, err := t3IdentityFor(addr)
	if err != nil {
		t.Fatal(err)
	}
	// A temp file left by a crash, with wider permissions, must not leak the secret.
	dir := filepath.Join(data, "t3code", "plugins")
	name := "github.com+marcelocantos+vellum+49152.json"
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "."+name+".tmp"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	remove, err := t3Advertise(ident, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer remove()
	file := filepath.Join(dir, name)
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	// Windows has no POSIX permission bits to check.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("manifest mode %v, want 0600", info.Mode().Perm())
	}
	raw, _ := os.ReadFile(file)
	var m t3Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m.Secret != ident.secret || len(m.Secret) < 32 || m.Connection.BaseURL != "http://127.0.0.1:49152/t3" {
		t.Fatalf("manifest %s", raw)
	}
}

func newIdentifiedFixture(t *testing.T) (*t3Fixture, *t3Identity) {
	t.Helper()
	f := newT3Fixture(t)
	ident, err := newT3Identity(f.ts.URL + T3PluginPath)
	if err != nil {
		t.Fatal(err)
	}
	f.s.t3Identity = ident
	return f, ident
}

func TestT3Probe_ProvesTheSecretOnlyWhenChallenged(t *testing.T) {
	f, ident := newIdentifiedFixture(t)
	probe := func(nonce string) map[string]any {
		req, _ := http.NewRequest(http.MethodGet, f.ts.URL+T3PluginPath, nil)
		if nonce != "" {
			req.Header.Set(t3NonceHeader, nonce)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var body map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		return body
	}
	if _, ok := probe("")["proof"]; ok {
		t.Fatal("a proof nobody asked for")
	}
	if got, want := probe(t3VectorNonce)["proof"], ident.proof(t3ProofProbe, t3VectorNonce); got != want {
		t.Fatalf("proof %v, want %s", got, want)
	}
}

func TestT3Socket_HelloGetsAHelloAck(t *testing.T) {
	f, ident := newIdentifiedFixture(t)
	hello := `{"type":"hello","protocol":1,"nonce":"` + t3VectorNonce + `"}`
	answers := f.ask(t, hello, `{"type":"subscribe","protocol":1,"subscriptionId":"s1"}`)
	if answers[0]["type"] != "hello-ack" || answers[0]["proof"] != ident.proof(t3ProofSocket, t3VectorNonce) {
		t.Fatalf("answer %v", answers[0])
	}
	if answers[1]["type"] != "panels" {
		t.Fatalf("the socket stopped serving after the hello: %v", answers[1])
	}
}

func TestT3Socket_AHelloItCannotAnswerClosesTheSocket(t *testing.T) {
	f, _ := newIdentifiedFixture(t)
	var logged []string
	f.s.Log = func(msg string) { logged = append(logged, msg) }
	for _, hello := range []string{
		`{"type":"hello","protocol":1}`,
		`{"type":"hello","protocol":2,"nonce":"abc"}`,
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(f.ts.URL, "http")+T3PluginPath, nil)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		_ = conn.Write(ctx, websocket.MessageText, []byte(hello))
		_, _, err = conn.Read(ctx)
		if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
			t.Errorf("%s: read error %v, want a policy-violation close", hello, err)
		}
		cancel()
		conn.CloseNow()
	}
	if len(logged) != 2 {
		t.Errorf("handshake failures logged: %q", logged)
	}
	// A viewer with no identity cannot answer either, and says so.
	f.s.t3Identity = nil
	logged = nil
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(f.ts.URL, "http")+T3PluginPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"hello","protocol":1,"nonce":"abc"}`))
	if _, _, err := conn.Read(ctx); websocket.CloseStatus(err) != websocket.StatusPolicyViolation || len(logged) != 1 {
		t.Errorf("identity-less hello: %v, logged %q", err, logged)
	}
}

// T3 grants a card's directory and nothing beside it, so every URL the card
// page uses must resolve inside /c/, and each must be served there.
func TestT3Card_EverythingItLoadsIsInTheCardDirectory(t *testing.T) {
	f := newT3Fixture(t)
	answers := f.ask(t, linkRequest("r1", f.doc))
	cardPath := answers[0]["web"].(map[string]any)["path"].(string)
	if filepathDir(cardPath) != t3CardPrefix {
		t.Fatalf("card path %q is not directly in %s", cardPath, t3CardPrefix)
	}
	_, page := f.get(t, cardPath)
	base, _ := url.Parse("http://gateway/api/plugin-panels/GRANT/" + strings.TrimPrefix(cardPath, t3CardPrefix))
	refs := regexp.MustCompile(`(?:href|src|data-api|data-docs|data-editor)="(\.[^"#]*)`).FindAllStringSubmatch(page, -1)
	if len(refs) < 5 {
		t.Fatalf("found only %d relative references", len(refs))
	}
	for _, m := range refs {
		ref, _ := url.Parse(m[1])
		got := base.ResolveReference(ref).Path
		rest, ok := strings.CutPrefix(got, "/api/plugin-panels/GRANT/")
		if !ok {
			t.Errorf("%s resolves to %s, outside the card's directory", m[1], got)
			continue
		}
		// Served images and the favicon answer; the rest are prefixes.
		if strings.HasSuffix(rest, "favicon.svg") {
			if resp, _ := f.get(t, t3CardPrefix+rest); resp.StatusCode != http.StatusOK {
				t.Errorf("%s: status %d", t3CardPrefix+rest, resp.StatusCode)
			}
		}
	}
}

func filepathDir(p string) string { return p[:strings.LastIndex(p, "/")+1] }

func TestT3_UnroutableCardDirectoryPathsAre404(t *testing.T) {
	f := newT3Fixture(t)
	for _, path := range []string{t3CardPrefix, t3CardPrefix + "a/" + t3Token(f.doc), t3CardPrefix + "nonsense"} {
		if resp, _ := f.get(t, path); resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", path, resp.StatusCode)
		}
	}
}
