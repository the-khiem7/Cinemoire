//go:build testhooks

package main

import "os"

// testOpen names a window to open at start, read only by a build with the
// testhooks tag, so a test can reach a window without the tray icon.
func testOpen() string { return os.Getenv("CINEMOIRE_TEST_OPEN") }
