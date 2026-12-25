// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package confluence

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
)

func TestLoadCredential_RoundTripOmitsSecretFromErrors(t *testing.T) {
	keyring.MockInit()
	const token = "round-trip-token-should-stay-hidden"
	want := Credential{Site: "https://example.atlassian.net", Email: "publisher@example.test", Token: token}
	if err := StoreCredential(want); err != nil {
		t.Fatal(err)
	}
	got, err := LoadCredential()
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("got %+v", got)
	}
	if err := keyring.Delete(keychainService, keychainAccount); err != nil {
		t.Fatal(err)
	}
	_, err = LoadCredential()
	if err == nil || !strings.Contains(err.Error(), "keychain") || strings.Contains(err.Error(), token) {
		t.Fatalf("err=%v", err)
	}

	if err := keyring.Set(keychainService, keychainAccount, token); err != nil {
		t.Fatal(err)
	}
	_, err = LoadCredential()
	if err == nil || strings.Contains(err.Error(), token) {
		t.Fatalf("malformed item error contains the secret: %v", err)
	}
}

func TestStoreCredential_RejectsBlank(t *testing.T) {
	keyring.MockInit()
	if err := StoreCredential(Credential{Site: "https://example.atlassian.net", Email: "a@b.c"}); err == nil {
		t.Fatal("blank token was stored")
	}
}

func TestKeychainThatNeverAnswersIsGivenUpOn(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	_, err := keychain(10*time.Millisecond, func() (string, error) { <-release; return "", nil })
	if !errors.Is(err, errKeychainSilent) {
		t.Fatalf("err = %v", err)
	}
}
