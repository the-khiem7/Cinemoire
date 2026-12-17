// Package watch reports finished recordings found in one folder.
package watch

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Config controls a Watch.
type Config struct {
	Dir         string        // folder to poll (not recursive)
	Exts        []string      // accepted extensions; default .mkv .mp4 .mov .flv .ts
	Interval    time.Duration // poll interval; default 2s
	StablePolls int           // consecutive polls with unchanged size; default 3

	// RemuxFrom and RemuxTo enable remux handling when both are set. Files with
	// the RemuxFrom extension are never emitted; the file with the same stem
	// and the RemuxTo extension is emitted once it is finished.
	RemuxFrom string
	RemuxTo   string
}

// DefaultExts is the default list of recording extensions.
var DefaultExts = []string{".mkv", ".mp4", ".mov", ".flv", ".ts"}

func (c *Config) setDefaults() {
	if len(c.Exts) == 0 {
		c.Exts = DefaultExts
	}
	if c.Interval <= 0 {
		c.Interval = 2 * time.Second
	}
	if c.StablePolls <= 0 {
		c.StablePolls = 3
	}
}

func (c *Config) remux() bool { return c.RemuxFrom != "" && c.RemuxTo != "" }

// accepts reports whether name is a candidate recording.
func (c *Config) accepts(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	if c.remux() && ext == strings.ToLower(c.RemuxFrom) {
		return false // the remuxed target is emitted instead
	}
	if c.remux() && ext == strings.ToLower(c.RemuxTo) {
		return true
	}
	for _, e := range c.Exts {
		if ext == strings.ToLower(e) {
			return true
		}
	}
	return false
}

type seen struct {
	size   int64
	stable int
}

// Watch polls cfg.Dir until ctx ends and sends each finished recording path
// once. The channel is closed when ctx ends. Files present at start count.
func Watch(ctx context.Context, cfg Config) (<-chan string, error) {
	cfg.setDefaults()
	if fi, err := os.Stat(cfg.Dir); err != nil {
		return nil, err
	} else if !fi.IsDir() {
		return nil, fmt.Errorf("watch: %s is not a folder", cfg.Dir)
	}
	out := make(chan string)
	go func() {
		defer close(out)
		tracked := map[string]*seen{}
		emitted := map[string]bool{}
		tick := time.NewTicker(cfg.Interval)
		defer tick.Stop()
		for {
			for _, p := range poll(cfg, tracked, emitted) {
				select {
				case out <- p:
				case <-ctx.Done():
					return
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	return out, nil
}

// poll runs one scan and returns the files that just became finished.
func poll(cfg Config, tracked map[string]*seen, emitted map[string]bool) []string {
	entries, err := os.ReadDir(cfg.Dir)
	if err != nil {
		return nil
	}
	present := map[string]bool{}
	var ready []string
	for _, e := range entries {
		if e.IsDir() || !cfg.accepts(e.Name()) {
			continue
		}
		p := filepath.Join(cfg.Dir, e.Name())
		present[p] = true
		if emitted[p] {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		s := tracked[p]
		if s == nil {
			s = &seen{size: fi.Size()}
			tracked[p] = s
		} else if s.size == fi.Size() {
			s.stable++
		} else {
			s.size, s.stable = fi.Size(), 0
		}
		if s.size > 0 && s.stable >= cfg.StablePolls && canOpenExclusive(p) {
			emitted[p] = true
			delete(tracked, p)
			ready = append(ready, p)
		}
	}
	for p := range tracked {
		if !present[p] {
			delete(tracked, p)
		}
	}
	return ready
}
