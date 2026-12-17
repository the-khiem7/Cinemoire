// Package shell is the logic behind the tray and the queue window: what the
// tray shows for an engine status, which notice becomes a toast, the rows of
// the queue window, and the bandwidth limit. It has no GUI code; cmd/cinemoire
// draws the windows and the tray from what this package returns.
package shell

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// mebi is the size of "MB" in the interface: the same 1024 based unit that
// Windows Explorer shows.
const mebi = 1 << 20

// HumanSize writes a byte count as "860 MB" or "3.4 GB": one decimal below 10,
// none from 10 up.
func HumanSize(n int64) string {
	if n < 0 {
		n = 0
	}
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	v := float64(n)
	for _, unit := range []string{"KB", "MB", "GB", "TB"} {
		v /= 1024
		if v < 1024 || unit == "TB" {
			if v < 10 {
				return fmt.Sprintf("%.1f %s", v, unit)
			}
			return fmt.Sprintf("%.0f %s", v, unit)
		}
	}
	return ""
}

// HumanSpeed writes bytes per second as "18 MB/s".
func HumanSpeed(bytesPerSecond int64) string { return HumanSize(bytesPerSecond) + "/s" }

// FileName returns the last element of a path written with either separator.
func FileName(p string) string {
	if i := strings.LastIndexAny(p, `\/`); i >= 0 {
		return p[i+1:]
	}
	return p
}

// LimitText is the bandwidth limit as the header and the menu show it.
func LimitText(bytesPerSecond int64) string {
	if bytesPerSecond <= 0 {
		return "none"
	}
	return mbpsText(bytesPerSecond) + " MB/s"
}

// mbpsText writes a rate as a number of MB/s, with a decimal only when needed.
func mbpsText(bytesPerSecond int64) string {
	v := float64(bytesPerSecond) / mebi
	if v == float64(int64(v)) {
		return strconv.FormatInt(int64(v), 10)
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), ".")
}

// Limits the Custom prompt accepts, in MB/s.
const (
	minCustomMBps = 0.1
	maxCustomMBps = 1000
)

// Presets are the fixed entries of the bandwidth submenu, in bytes per second.
var Presets = []int64{2 * mebi, 5 * mebi, 10 * mebi}

// ErrLimitText is returned by ParseMBps for text that is not a usable number.
var ErrLimitText = errors.New("Type a number of MB/s between 0.1 and 1000, or 0 for no limit.")

// ParseMBps turns what the user typed in the Custom prompt into bytes per
// second. "0" means no limit. A comma is accepted as the decimal mark and a
// trailing "MB/s" is ignored.
func ParseMBps(text string) (int64, error) {
	t := strings.ToLower(strings.TrimSpace(text))
	t = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(t, "mb/s"), "mb"))
	t = strings.ReplaceAll(t, ",", ".")
	if t == "" {
		return 0, ErrLimitText
	}
	f, err := strconv.ParseFloat(t, 64)
	if err != nil || f != f { // not a number, or NaN
		return 0, ErrLimitText
	}
	if f == 0 {
		return 0, nil
	}
	if f < minCustomMBps || f > maxCustomMBps {
		return 0, ErrLimitText
	}
	return int64(f * mebi), nil
}
