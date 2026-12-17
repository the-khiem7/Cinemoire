//go:build !testhooks

package startup

// hook does nothing in a normal build: the real store and DefaultName are used.
func hook(*Entry) {}
