// Command spikeupload is a thin CLI around upload.Uploader for the
// kill-and-resume harness. It is not a product entry point.
package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"time"

	"cinemoire/internal/upload"
)

type slow struct {
	rt http.RoundTripper
	d  time.Duration
}

func (s slow) RoundTrip(r *http.Request) (*http.Response, error) {
	time.Sleep(s.d)
	return s.rt.RoundTrip(r)
}

func main() {
	file := flag.String("file", "", "file to upload")
	server := flag.String("server", "", "server base URL")
	state := flag.String("state", "", "state file path")
	chunk := flag.Int64("chunk", 4<<20, "chunk size in bytes (multiple of 256 KiB)")
	throttle := flag.Duration("throttle", 0, "delay before every request")
	flag.Parse()
	u, err := upload.New(upload.Config{
		FilePath: *file, StatePath: *state, BaseURL: *server, ChunkSize: *chunk,
		Client:   &http.Client{Transport: slow{http.DefaultTransport, *throttle}},
		Metadata: upload.Metadata{Title: "harness", RecordingDate: time.Date(2024, 5, 17, 20, 30, 0, 0, time.UTC)},
		Backoff:  upload.Backoff{Initial: 50 * time.Millisecond, Max: time.Second},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	res, err := u.Run(context.Background())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("done", res.VideoID)
}
