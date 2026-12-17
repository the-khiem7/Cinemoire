//go:build testhooks

package startup

import "os"

// Environment variables read only by a build with the testhooks tag, used to
// launch the app in a test without touching the startup entries of the machine.
const (
	// FakeEnv set to "1" keeps the startup entry in memory.
	FakeEnv = "CINEMOIRE_TEST_FAKE_STARTUP"
	// NameEnv replaces DefaultName.
	NameEnv = "CINEMOIRE_TEST_RUN_VALUE"
)

func hook(e *Entry) {
	if os.Getenv(FakeEnv) == "1" {
		e.Store = NewMemoryStore()
	}
	if n := os.Getenv(NameEnv); n != "" {
		e.Name = n
	}
}
