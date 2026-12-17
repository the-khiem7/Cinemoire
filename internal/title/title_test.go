package title

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestMake(t *testing.T) {
	created := time.Date(2026, 12, 17, 9, 5, 0, 0, time.Local)
	loc := time.Local
	long := strings.Repeat("x", 300)

	tests := []struct {
		name     string
		path     string
		want     string
		wantDate time.Time
	}{
		{"obs default", `C:\rec\2026-12-18 14-03-22.mkv`, "2026-12-18 14-03-22", time.Date(2026, 12, 18, 14, 3, 22, 0, loc)},
		{"underscore", `C:\rec\2026-12-18_14-03-22.mp4`, "2026-12-18_14-03-22", time.Date(2026, 12, 18, 14, 3, 22, 0, loc)},
		{"compact", `/rec/20261218-140322.mov`, "20261218-140322", time.Date(2026, 12, 18, 14, 3, 22, 0, loc)},
		{"custom suffix", `/rec/2026-12-18 14-03-22 stream.mkv`, "2026-12-18 14-03-22 stream", time.Date(2026, 12, 18, 14, 3, 22, 0, loc)},
		{"no date", `/rec/my game.mkv`, "2026-12-17 09-05 - my game", created},
		{"already prefixed", `/rec/2026-12-17 09-05 - my game.mkv`, "2026-12-17 09-05 - my game", created},
		{"month 13", `/rec/2026-13-18 14-03-22.mkv`, "2026-12-17 09-05 - 2026-13-18 14-03-22", created},
		{"digits glued", `/rec/120261218140322.mkv`, "2026-12-17 09-05 - 120261218140322", created},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, d := Make(tc.path, created)
			if got != tc.want {
				t.Errorf("title = %q, want %q", got, tc.want)
			}
			if !d.Equal(tc.wantDate) {
				t.Errorf("date = %v, want %v", d, tc.wantDate)
			}
		})
	}

	t.Run("long stem without date", func(t *testing.T) {
		got, _ := Make("/rec/"+long+".mkv", created)
		if n := utf8.RuneCountInString(got); n != MaxLen {
			t.Errorf("len = %d, want %d", n, MaxLen)
		}
		if !strings.HasPrefix(got, "2026-12-17 09-05 - x") {
			t.Errorf("date part cut: %q", got)
		}
	})
	t.Run("long stem with date", func(t *testing.T) {
		got, d := Make("/rec/2026-12-18 14-03-22 "+long+".mkv", created)
		if utf8.RuneCountInString(got) != MaxLen || !strings.HasPrefix(got, "2026-12-18 14-03-22 ") {
			t.Errorf("bad title %q", got)
		}
		if d.Day() != 18 {
			t.Errorf("date = %v", d)
		}
	})
	t.Run("date beyond limit kept", func(t *testing.T) {
		got, _ := Make("/rec/"+long+" 2026-12-18 14-03-22.mkv", created)
		if !strings.HasPrefix(got, "2026-12-18 14-03-22") || utf8.RuneCountInString(got) > MaxLen {
			t.Errorf("bad title %q", got)
		}
	})
	t.Run("idempotent", func(t *testing.T) {
		first, _ := Make("/rec/game.mkv", created)
		second, _ := Make("/rec/"+first+".mkv", created)
		if first != second {
			t.Errorf("%q != %q", first, second)
		}
	})
}
