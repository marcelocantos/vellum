// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// T3 Code lets a plugin write into agents only after the plugin proves it
// wrote its discovery file: an HMAC keyed by the file's secret over the
// proof prefix, the context, the plugin id, the file's baseUrl and T3's
// fresh nonce, one per line (docs/operations/panel-plugins.md, "Proving
// identity"). Without the proof T3 treats the plugin as unverified.
const (
	t3ProofPrefix = "t3code-plugin-proof-v2"
	// t3ProofProbe and t3ProofSocket name where a proof is given: the
	// HTTP probe or the plugin socket.
	t3ProofProbe  = "probe"
	t3ProofSocket = "ws"
	// t3NonceHeader carries T3's challenge on the probe.
	t3NonceHeader = "X-T3-Nonce"
	// t3NonceLimit bounds what is hashed; T3's nonces are 32 hex characters.
	t3NonceLimit = 128
	t3SecretSize = 32
)

// t3Identity is what this process proves to T3: the secret it wrote into
// its discovery file, bound to the exact baseUrl it advertised.
type t3Identity struct {
	secret  string
	baseURL string
}

// newT3Identity makes a fresh secret for an endpoint. T3 refuses a
// hostname such as localhost, so baseURL must carry an IP literal.
func newT3Identity(baseURL string) (*t3Identity, error) {
	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("T3 baseUrl %q: %w", baseURL, err)
	}
	if net.ParseIP(strings.Trim(u.Hostname(), "[]")) == nil {
		return nil, fmt.Errorf("T3 baseUrl %q must use an IP address, not a hostname", baseURL)
	}
	raw := make([]byte, t3SecretSize)
	if _, err := rand.Read(raw); err != nil {
		return nil, fmt.Errorf("generate T3 plugin secret: %w", err)
	}
	return &t3Identity{secret: base64.RawURLEncoding.EncodeToString(raw), baseURL: baseURL}, nil
}

// t3Proof is the lowercase hex HMAC-SHA256 T3 expects.
func t3Proof(secret, context, id, baseURL, nonce string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%s\n%s\n%s\n%s\n%s", t3ProofPrefix, context, id, baseURL, nonce)
	return hex.EncodeToString(mac.Sum(nil))
}

func (i *t3Identity) proof(context, nonce string) string {
	return t3Proof(i.secret, context, T3PluginID, i.baseURL, nonce)
}

// usableT3Nonce reports whether T3's challenge is worth answering: a
// non-empty, bounded string of lowercase hex, as T3 sends.
func usableT3Nonce(nonce string) bool {
	if nonce == "" || len(nonce) > t3NonceLimit {
		return false
	}
	for i := 0; i < len(nonce); i++ {
		if c := nonce[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func (s *Server) t3Logf(format string, args ...any) {
	if s.Log != nil {
		s.Log(fmt.Sprintf(format, args...))
	}
}

// t3IdentityFor makes the identity for a listener: its baseUrl names the
// address the listener is bound to, an IP literal as T3 requires. T3 Code
// connects only to 127.0.0.1 and [::1], so a listener on any other address
// (127.0.0.2, 0.0.0.0, a LAN address) is not advertised: the manifest must
// name the address the listener is bound to, and another process can bind
// 127.0.0.1 or [::1] on the same port and relay T3's challenges.
func t3IdentityFor(ln net.Addr) (*t3Identity, error) {
	ta, ok := ln.(*net.TCPAddr)
	if !ok {
		return nil, fmt.Errorf("not a TCP listener")
	}
	if !ta.IP.Equal(net.IPv4(127, 0, 0, 1)) && !ta.IP.Equal(net.IPv6loopback) {
		return nil, fmt.Errorf("T3 Code connects only to 127.0.0.1 and [::1], so a listener on %s is not advertised", ta.IP)
	}
	return newT3Identity("http://" + net.JoinHostPort(ta.IP.String(), strconv.Itoa(ta.Port)) + T3PluginPath)
}
