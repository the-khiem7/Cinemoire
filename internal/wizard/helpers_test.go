package wizard

import (
	"time"

	"golang.org/x/oauth2"
)

type errString string

func (e errString) Error() string { return string(e) }

func tokenWithRefresh() *oauth2.Token {
	return &oauth2.Token{AccessToken: "acc-0", RefreshToken: "ref-0", TokenType: "Bearer", Expiry: time.Now().Add(time.Hour)}
}
