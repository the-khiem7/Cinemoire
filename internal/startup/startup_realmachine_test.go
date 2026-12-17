//go:build windows && realmachine

// These tests write to the real HKCU Run key, under a unique value name that
// is deleted afterwards. They run only with -tags realmachine, after a
// per-run yes from the owner (see the pack).

package startup

import (
	"crypto/rand"
	"encoding/hex"
	"testing"

	"golang.org/x/sys/windows/registry"
)

func realEntry(t *testing.T) Entry {
	t.Helper()
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	e := Entry{Name: "CinemoireTest-" + hex.EncodeToString(b), Command: Command(`C:\Program Files\Example App\app.exe`), Store: Registry()}
	t.Cleanup(func() {
		if err := e.Disable(); err != nil {
			t.Errorf("cleanup: %v", err)
		}
		if v, _ := e.Current(); v != "" {
			t.Errorf("value %s left behind", e.Name)
		}
	})
	return e
}

func TestRegistryEnableDisable(t *testing.T) {
	e := realEntry(t)
	if on, err := e.Enabled(); err != nil || on {
		t.Fatalf("before: on=%v err=%v", on, err)
	}
	if err := e.Enable(); err != nil {
		t.Fatal(err)
	}
	if on, err := e.Enabled(); err != nil || !on {
		t.Fatalf("after Enable: on=%v err=%v", on, err)
	}
	if got, _ := e.Current(); got != e.Command {
		t.Fatalf("command = %q", got)
	}
	if err := e.Disable(); err != nil {
		t.Fatal(err)
	}
	if on, _ := e.Enabled(); on {
		t.Fatal("still on after Disable")
	}
	if err := e.Disable(); err != nil {
		t.Fatalf("second Disable: %v", err)
	}
}

func TestRegistryTurnedOffMark(t *testing.T) {
	e := realEntry(t)
	if err := e.Enable(); err != nil {
		t.Fatal(err)
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, ApprovedKey, registry.SET_VALUE)
	if err != nil {
		t.Skipf("the approval key is not there: %v", err)
	}
	err = k.SetBinaryValue(e.Name, []byte{3, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	k.Close()
	if err != nil {
		t.Fatal(err)
	}
	if on, _ := e.Enabled(); on {
		t.Fatal("an entry Windows turned off reads as on")
	}
	if err := e.Enable(); err != nil {
		t.Fatal(err)
	}
	if on, _ := e.Enabled(); !on {
		t.Fatal("Enable did not clear the mark")
	}
}
