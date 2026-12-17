package shell

import (
	"strings"
	"unicode/utf8"

	"cinemoire/internal/engine"
)

// Toast is one Windows notification.
type Toast struct {
	// ID is unique per notice, so two notices never replace each other.
	ID    string
	Title string
	Body  string
}

// maxToastBody keeps a long error text inside what a toast can show.
const maxToastBody = 220

// ToastFor maps an engine notice to a toast. Only the four notice kinds make
// one (failure, processing failed, signed out, quota); anything else, or a
// notice without text, makes none.
func ToastFor(n engine.Notice) (Toast, bool) {
	switch n.Kind {
	case engine.NoticeFailure, engine.NoticeProcessingFailed, engine.NoticeSignedOut, engine.NoticeQuota:
	default:
		return Toast{}, false
	}
	body := strings.Join(strings.Fields(n.Text), " ")
	if body == "" {
		return Toast{}, false
	}
	if utf8.RuneCountInString(body) > maxToastBody {
		body = string([]rune(body)[:maxToastBody-1]) + "…"
	}
	return Toast{ID: toastID(n), Title: AppName, Body: body}, true
}

func toastID(n engine.Notice) string {
	return string(n.Kind) + "-" + n.JobID + "-" + n.At.UTC().Format("20060102T150405.000000000")
}
