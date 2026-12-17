//go:build !testhooks

package main

// testOpen opens nothing in a normal build.
func testOpen() string { return "" }
