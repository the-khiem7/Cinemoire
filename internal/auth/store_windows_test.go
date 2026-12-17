//go:build windows

package auth

import "testing"

func TestDefaultTargetNames(t *testing.T) {
	s := NewWindowsStore()
	if s.clientTarget != "Cinemoire client" || s.tokenTarget != "Cinemoire token" {
		t.Errorf("%q %q", s.clientTarget, s.tokenTarget)
	}
}
