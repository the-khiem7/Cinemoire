//go:build testhooks

package startup

import "testing"

func TestHookSwitchesToMemory(t *testing.T) {
	t.Setenv(FakeEnv, "1")
	t.Setenv(NameEnv, "CinemoireTest-x")
	e, err := ForExe()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := e.Store.(*MemoryStore); !ok || e.Name != "CinemoireTest-x" {
		t.Fatalf("%+v", e)
	}
}
