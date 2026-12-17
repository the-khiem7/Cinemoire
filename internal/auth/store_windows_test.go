//go:build windows

package auth

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"golang.org/x/oauth2"
)

func TestWindowsStore(t *testing.T) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	s := NewWindowsStoreSuffix("test-" + hex.EncodeToString(b))
	t.Cleanup(func() { _ = s.Delete() })
	storeRoundTrip(t, s)
}

func TestWindowsStoreSize(t *testing.T) {
	s := NewWindowsStoreSuffix("test-size")
	t.Cleanup(func() { _ = s.Delete() })
	err := s.SaveToken(&oauth2.Token{AccessToken: strings.Repeat("a", maxCredentialBlobSize)})
	if err == nil {
		t.Fatal("oversized blob accepted")
	}
	if _, err := s.LoadToken(); !errors.Is(err, ErrNotFound) {
		t.Errorf("got %v", err)
	}
}

func TestDefaultTargetNames(t *testing.T) {
	s := NewWindowsStore()
	if s.clientTarget != "Cinemoire client" || s.tokenTarget != "Cinemoire token" {
		t.Errorf("%q %q", s.clientTarget, s.tokenTarget)
	}
}
