// Command genicon draws the app icon and writes it as a multi-size .ico.
//
// Run it from the repository root to regenerate the committed file:
//
//	go run ./cmd/cinemoire/build/genicon
//
// then rebuild the Windows resource with cmd/cinemoire/build/winres.ps1.
package main

import (
	"flag"
	"log"
	"os"
	"path/filepath"

	"cinemoire/internal/brand"
)

func main() {
	out := flag.String("o", filepath.Join("cmd", "cinemoire", "build", "app.ico"), "output .ico file")
	flag.Parse()
	if err := os.WriteFile(*out, brand.ICO(brand.IconSizes), 0o644); err != nil {
		log.Fatal(err)
	}
}
