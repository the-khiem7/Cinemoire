package wizard

import (
	"context"
	"encoding/json"
	"io"
	"net/http"

	"cinemoire/internal/auth"
)

// YouTubeChannel returns an Identify function that reads the title of the
// signed-in YouTube channel. It returns "" on any problem: the name is only
// shown to the user and a failure must not fail the sign in.
func YouTubeChannel(st auth.Store) func(context.Context) string {
	return func(ctx context.Context) string {
		hc, err := auth.HTTPClient(ctx, st)
		if err != nil {
			return ""
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet,
			"https://www.googleapis.com/youtube/v3/channels?part=snippet&mine=true", nil)
		if err != nil {
			return ""
		}
		resp, err := hc.Do(req)
		if err != nil {
			return ""
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return ""
		}
		var out struct {
			Items []struct {
				Snippet struct {
					Title string `json:"title"`
				} `json:"snippet"`
			} `json:"items"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil || len(out.Items) == 0 {
			return ""
		}
		return out.Items[0].Snippet.Title
	}
}
