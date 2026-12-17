package processing

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"google.golang.org/api/option"
	"google.golang.org/api/youtube/v3"
)

// YouTube is a Fetcher backed by the YouTube Data API.
type YouTube struct {
	svc *youtube.Service
}

// NewYouTube builds a Fetcher from an authorized client. Extra options, such
// as option.WithEndpoint, are applied after the client.
func NewYouTube(ctx context.Context, c *http.Client, opts ...option.ClientOption) (*YouTube, error) {
	opts = append([]option.ClientOption{option.WithHTTPClient(c)}, opts...)
	svc, err := youtube.NewService(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("processing: create service: %w", err)
	}
	return &YouTube{svc: svc}, nil
}

// Status implements Fetcher.
func (y *YouTube) Status(ctx context.Context, videoID string) (Status, error) {
	resp, err := y.svc.Videos.List([]string{"status", "processingDetails"}).Id(videoID).Context(ctx).Do()
	if err != nil {
		return Status{}, fmt.Errorf("processing: list video %s: %w", videoID, err)
	}
	if len(resp.Items) == 0 {
		return Status{}, errors.New("processing: video " + videoID + " not found")
	}
	v := resp.Items[0]
	var s Status
	if v.Status != nil {
		s.UploadStatus = v.Status.UploadStatus
		s.FailureReason = v.Status.FailureReason
		s.RejectionReason = v.Status.RejectionReason
		s.PrivacyStatus = v.Status.PrivacyStatus
	}
	if v.ProcessingDetails != nil {
		s.ProcessingStatus = v.ProcessingDetails.ProcessingStatus
	}
	return s, nil
}
