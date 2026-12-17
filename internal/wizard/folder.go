package wizard

import (
	"os"
	"path/filepath"
	"strings"
)

// cleanPath trims spaces and the quotes Windows adds when a path is copied.
func cleanPath(p string) string {
	p = strings.TrimSpace(p)
	p = strings.Trim(p, `"`)
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	return filepath.Clean(p)
}

// checkFolder validates a recording folder: a full path to a folder that exists.
func checkFolder(p string) Check {
	if p == "" {
		return Check{Message: "Choose the folder where OBS saves recordings."}
	}
	if !filepath.IsAbs(p) {
		return Check{Message: "Use the full path of the folder, starting with the drive letter."}
	}
	fi, err := os.Stat(p)
	if err != nil {
		if os.IsNotExist(err) {
			return Check{Message: "This folder does not exist."}
		}
		return Check{Message: "Cinemoire cannot open this folder."}
	}
	if !fi.IsDir() {
		return Check{Message: "This is a file. Choose a folder."}
	}
	if _, err := os.ReadDir(p); err != nil {
		return Check{Message: "Cinemoire cannot read this folder."}
	}
	return Check{OK: true, Message: "Folder found."}
}

// CheckFolder cleans a typed or picked path and validates it as a recording
// folder. It returns the cleaned path with the result.
func CheckFolder(p string) (string, Check) {
	p = cleanPath(p)
	return p, checkFolder(p)
}
