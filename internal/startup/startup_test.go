package startup

import (
	"strings"
	"testing"
)

// These tests use the in-memory store only. The registry store is tested in
// startup_realmachine_test.go, which needs -tags realmachine and the owner's yes.

func TestEnableDisable(t *testing.T) {
	m := NewMemoryStore()
	e := Entry{Name: DefaultName, Command: Command(`C:\Program Files\Example App\app.exe`), Store: m}
	if on, err := e.Enabled(); err != nil || on {
		t.Fatalf("before: on=%v err=%v", on, err)
	}
	if err := e.Enable(); err != nil {
		t.Fatal(err)
	}
	if on, err := e.Enabled(); err != nil || !on {
		t.Fatalf("after Enable: on=%v err=%v", on, err)
	}
	if got, _ := e.Current(); got != `"C:\Program Files\Example App\app.exe"` {
		t.Fatalf("command = %q", got)
	}
	if err := e.Enable(); err != nil {
		t.Fatal(err)
	}
	if err := e.Disable(); err != nil {
		t.Fatal(err)
	}
	if on, _ := e.Enabled(); on {
		t.Fatal("still on after Disable")
	}
	if got, _ := e.Current(); got != "" {
		t.Fatalf("value still there: %q", got)
	}
	if err := e.Disable(); err != nil {
		t.Fatalf("second Disable: %v", err)
	}
}

func TestTurnedOffReadsAsOffAndEnableClearsIt(t *testing.T) {
	m := NewMemoryStore()
	e := Entry{Name: DefaultName, Command: `"x.exe"`, Store: m}
	_ = e.Enable()
	m.MarkTurnedOff(e.Name)
	if on, _ := e.Enabled(); on {
		t.Fatal("an entry Windows turned off reads as on")
	}
	if err := e.Enable(); err != nil {
		t.Fatal(err)
	}
	if on, _ := e.Enabled(); !on {
		t.Fatal("Enable did not clear the mark")
	}
	m.MarkTurnedOff(e.Name)
	_ = e.Disable()
	if m.TurnedOff(e.Name) {
		t.Fatal("Disable left the mark")
	}
}

func TestEntryNeedsNameAndStore(t *testing.T) {
	for _, e := range []Entry{{Command: "x", Store: NewMemoryStore()}, {Name: "n", Command: "x"}} {
		if _, err := e.Enabled(); err == nil {
			t.Errorf("%+v: Enabled accepted", e)
		}
		if err := e.Enable(); err == nil {
			t.Errorf("%+v: Enable accepted", e)
		}
		if err := e.Disable(); err == nil {
			t.Errorf("%+v: Disable accepted", e)
		}
	}
	if err := (Entry{Name: "n", Store: NewMemoryStore()}).Enable(); err == nil {
		t.Error("empty command accepted")
	}
}

func TestForExeQuotesTheProgram(t *testing.T) {
	e, err := ForExe()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(e.Command, `"`) || !strings.HasSuffix(e.Command, `"`) || e.Store == nil {
		t.Fatalf("%+v", e)
	}
	// ForExe only builds the entry: nothing is read or written here.
}
