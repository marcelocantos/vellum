// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package confluence

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/zalando/go-keyring"
)

// keychainService and keychainAccount name the single item that holds
// the site, the account email, and the API token. Nothing else in the
// process is a credential store: not config, not the environment, not flags.
const (
	keychainService = "com.marcelocantos.vellum"
	keychainAccount = "confluence"
)

// Credential is the Confluence Cloud basic-auth material. Site is the
// origin (https://example.atlassian.net), without a path and without
// embedded user info.
type Credential struct {
	Site  string `json:"site"`
	Email string `json:"email"`
	Token string `json:"token"`
}

// LoadCredential reads the OS keychain. A missing item is an error that
// names the keychain and does not contain a secret, because there is none.
func LoadCredential() (Credential, error) {
	raw, err := keyring.Get(keychainService, keychainAccount)
	if err != nil {
		if errors.Is(err, keyring.ErrNotFound) {
			return Credential{}, fmt.Errorf("confluence: no API token in the OS keychain (service %s, account %s); run `vellum publish auth` and enter the site, email, and token", keychainService, keychainAccount)
		}
		// The keyring error is not wrapped: a backend message can echo the query.
		return Credential{}, fmt.Errorf("confluence: reading the OS keychain failed")
	}
	var c Credential
	if err := json.Unmarshal([]byte(raw), &c); err != nil || strings.TrimSpace(c.Site) == "" || strings.TrimSpace(c.Email) == "" || c.Token == "" {
		return Credential{}, fmt.Errorf("confluence: the OS keychain item is not a site, email, and token; run `vellum publish auth` again")
	}
	return c, nil
}

// StoreCredential writes cred to the OS keychain. It does not print cred.
func StoreCredential(cred Credential) error {
	cred.Site = strings.TrimSpace(cred.Site)
	cred.Email = strings.TrimSpace(cred.Email)
	if cred.Site == "" || cred.Email == "" || cred.Token == "" {
		return fmt.Errorf("confluence: site, email, and token are all required")
	}
	raw, err := json.Marshal(cred)
	if err != nil {
		return fmt.Errorf("confluence: encoding the keychain item failed")
	}
	if err := keyring.Set(keychainService, keychainAccount, string(raw)); err != nil {
		if errors.Is(err, keyring.ErrSetDataTooBig) {
			return fmt.Errorf("confluence: the keychain item is too large")
		}
		return fmt.Errorf("confluence: writing the OS keychain failed")
	}
	return nil
}
