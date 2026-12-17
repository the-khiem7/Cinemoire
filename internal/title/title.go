// Package title builds the YouTube title and recording date for a file.
package title

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// MaxLen is the YouTube title limit, counted in characters.
const MaxLen = 100

const prefixLayout = "2006-01-02 15-04"

var (
	dashed   = regexp.MustCompile(`(\d{4})-(\d{2})-(\d{2})[ _T](\d{2})-(\d{2})-(\d{2})`)
	prefixed = regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2}) (\d{2})-(\d{2}) - `)
	compact  = regexp.MustCompile(`(\d{4})(\d{2})(\d{2})[-_ ]?(\d{2})(\d{2})(\d{2})`)
)

// Make returns the title and recording date for the file at path.
// When the file name already holds a date and time, the stem is the title and
// the date comes from it. Otherwise the title is "YYYY-MM-DD HH-mm - <stem>"
// using created.
func Make(path string, created time.Time) (string, time.Time) {
	base := filepath.Base(path)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	stem = strings.TrimSpace(stem)

	if t, start, end, ok := findDate(stem); ok {
		return trimKeepingDate(stem, start, end), t
	}
	prefix := created.Format(prefixLayout) + " - "
	room := MaxLen - utf8.RuneCountInString(prefix)
	return prefix + strings.TrimSpace(cutRunes(stem, room)), created
}

// findDate returns the first valid date and time in s and its byte range.
func findDate(s string) (t time.Time, start, end int, ok bool) {
	for _, re := range []*regexp.Regexp{prefixed, dashed, compact} {
		for _, m := range re.FindAllStringSubmatchIndex(s, -1) {
			if m[0] > 0 && isDigit(s[m[0]-1]) || m[1] < len(s) && isDigit(s[m[1]]) {
				continue
			}
			var v [6]int // the minute-only prefix leaves seconds at 0
			for i := 0; 3+2*i < len(m); i++ {
				v[i], _ = strconv.Atoi(s[m[2+2*i]:m[3+2*i]])
			}
			d := time.Date(v[0], time.Month(v[1]), v[2], v[3], v[4], v[5], 0, time.Local)
			if d.Year() != v[0] || int(d.Month()) != v[1] || d.Day() != v[2] ||
				d.Hour() != v[3] || d.Minute() != v[4] || d.Second() != v[5] {
				continue
			}
			return d, m[0], m[1], true
		}
	}
	return time.Time{}, 0, 0, false
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

// trimKeepingDate shortens s to MaxLen characters without cutting the date
// part at [start,end).
func trimKeepingDate(s string, start, end int) string {
	if utf8.RuneCountInString(s) <= MaxLen {
		return s
	}
	if utf8.RuneCountInString(s[:end]) > MaxLen {
		s = s[start:]
	}
	return strings.TrimSpace(cutRunes(s, MaxLen))
}

func cutRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
