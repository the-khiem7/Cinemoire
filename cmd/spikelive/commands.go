package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"
	"google.golang.org/api/youtube/v3"

	"cinemoire/internal/processing"
	"cinemoire/internal/title"
	"cinemoire/internal/upload"
)

func cmdAuth(ctx context.Context, e *env, args []string) error {
	fs := newFlags(e, "auth")
	secret := fs.String("secret", "", "client secret JSON (installed format)")
	token := fs.String("token", "", "where to save the token JSON")
	open := fs.Bool("open", false, "open the authorization URL in the default browser")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := need(map[string]string{"secret": *secret, "token": *token}); err != nil {
		return err
	}
	cfg, err := loadConfig(*secret)
	if err != nil {
		return err
	}
	timeout := authTimeout
	if e.authTimeout > 0 {
		timeout = e.authTimeout
	}
	opener := openBrowser
	if e.openURL != nil {
		opener = e.openURL
	}
	tok, err := authorize(ctx, cfg, timeout, func(u string) {
		fmt.Fprintln(e.stdout, "Open this URL to authorize:")
		fmt.Fprintln(e.stdout, u)
		if e.onAuthURL != nil {
			e.onAuthURL(u)
		}
		if *open {
			if err := opener(u); err != nil {
				fmt.Fprintln(e.stderr, "could not open the browser:", err)
			}
		}
	})
	if err != nil {
		return err
	}
	if err := writeToken(*token, tok); err != nil {
		return fmt.Errorf("save token: %w", err)
	}
	fmt.Fprintln(e.stdout, "Token saved.")
	return nil
}

func (e *env) httpClient(ctx context.Context, secret, token string) (*http.Client, error) {
	if err := need(map[string]string{"secret": secret, "token": token}); err != nil {
		return nil, err
	}
	return e.client(ctx, secret, token)
}

func (e *env) service(ctx context.Context, c *http.Client) (*youtube.Service, error) {
	opts := []option.ClientOption{option.WithHTTPClient(c)}
	if e.apiEndpoint != "" {
		opts = append(opts, option.WithEndpoint(e.apiEndpoint))
	}
	return youtube.NewService(ctx, opts...)
}

func cmdUpload(ctx context.Context, e *env, args []string) error {
	fs := newFlags(e, "upload")
	secret := fs.String("secret", "", "client secret JSON")
	token := fs.String("token", "", "saved token JSON")
	file := fs.String("file", "", "video file to upload")
	state := fs.String("state", "", "resume state file")
	chunkS := fs.String("chunk", "8MiB", "chunk size, a multiple of 256KiB")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := need(map[string]string{"file": *file, "state": *state}); err != nil {
		return err
	}
	chunk, err := parseSize(*chunkS)
	if err != nil {
		return err
	}
	fi, err := os.Stat(*file)
	if err != nil {
		return err
	}
	c, err := e.httpClient(ctx, *secret, *token)
	if err != nil {
		return err
	}
	name, rec := title.Make(*file, fi.ModTime())

	var (
		started  time.Time
		base     int64
		lastStep = -1
	)
	u, err := upload.New(upload.Config{
		FilePath:  *file,
		StatePath: *state,
		Metadata:  upload.Metadata{Title: name, RecordingDate: rec},
		Client:    c,
		BaseURL:   e.uploadBase,
		ChunkSize: chunk,
		OnProgress: func(sent, total int64) {
			if started.IsZero() {
				started, base = time.Now(), sent
			}
			pct := int(sent * 100 / total)
			step := pct / 5
			if step <= lastStep {
				return
			}
			lastStep = step
			var rate float64
			if el := time.Since(started).Seconds(); el > 0 {
				rate = float64(sent-base) / el / 1e6
			}
			fmt.Fprintf(e.stdout, "%d / %d bytes  %3d%%  %.2f MB/s\n", sent, total, pct, rate)
		},
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(e.stdout, "Uploading %q as private\n", name)
	res, err := u.Run(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintln(e.stdout, "video id:", res.VideoID)
	return nil
}

func cmdWait(ctx context.Context, e *env, args []string) error {
	fs := newFlags(e, "wait")
	secret := fs.String("secret", "", "client secret JSON")
	token := fs.String("token", "", "saved token JSON")
	video := fs.String("video", "", "video id")
	interval := fs.Duration("interval", 15*time.Second, "poll interval")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := need(map[string]string{"video": *video}); err != nil {
		return err
	}
	c, err := e.httpClient(ctx, *secret, *token)
	if err != nil {
		return err
	}
	var opts []option.ClientOption
	if e.apiEndpoint != "" {
		opts = append(opts, option.WithEndpoint(e.apiEndpoint))
	}
	yt, err := processing.NewYouTube(ctx, c, opts...)
	if err != nil {
		return err
	}
	res, err := processing.Wait(ctx, yt, *video, processing.Options{Interval: *interval})
	if err != nil {
		return err
	}
	if res.State == processing.Done {
		fmt.Fprintln(e.stdout, "state: done")
	} else {
		fmt.Fprintln(e.stdout, "state: failed:", res.Reason)
	}
	st, err := yt.Status(ctx, *video)
	if err != nil {
		return err
	}
	fmt.Fprintln(e.stdout, "privacy:", st.PrivacyStatus)
	return nil
}

func cmdDelete(ctx context.Context, e *env, args []string) error {
	fs := newFlags(e, "delete")
	secret := fs.String("secret", "", "client secret JSON")
	token := fs.String("token", "", "saved token JSON")
	video := fs.String("video", "", "video id")
	yes := fs.Bool("yes", false, "confirm the deletion")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := need(map[string]string{"video": *video}); err != nil {
		return err
	}
	if !*yes {
		return errors.New("refusing to delete without -yes")
	}
	c, err := e.httpClient(ctx, *secret, *token)
	if err != nil {
		return err
	}
	svc, err := e.service(ctx, c)
	if err != nil {
		return err
	}
	if err := svc.Videos.Delete(*video).Context(ctx).Do(); err != nil {
		return fmt.Errorf("delete video: %w", err)
	}
	fmt.Fprintln(e.stdout, "deleted:", *video)
	return nil
}

func cmdList(ctx context.Context, e *env, args []string) error {
	fs := newFlags(e, "list")
	secret := fs.String("secret", "", "client secret JSON")
	token := fs.String("token", "", "saved token JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	c, err := e.httpClient(ctx, *secret, *token)
	if err != nil {
		return err
	}
	svc, err := e.service(ctx, c)
	if err != nil {
		return err
	}
	ch, err := svc.Channels.List([]string{"contentDetails"}).Mine(true).Context(ctx).Do()
	if err != nil {
		return fmt.Errorf("list channels: %w", err)
	}
	if len(ch.Items) == 0 || ch.Items[0].ContentDetails == nil {
		fmt.Fprintln(e.stdout, "no channel for this account")
		return nil
	}
	uploads := ch.Items[0].ContentDetails.RelatedPlaylists.Uploads
	items, err := svc.PlaylistItems.List([]string{"contentDetails"}).PlaylistId(uploads).MaxResults(50).Context(ctx).Do()
	if err != nil {
		// A channel that never uploaded can answer 404 for its uploads playlist.
		var ge *googleapi.Error
		if errors.As(err, &ge) && ge.Code == http.StatusNotFound {
			fmt.Fprintln(e.stdout, "no videos")
			return nil
		}
		return fmt.Errorf("list uploads: %w", err)
	}
	var ids []string
	for _, it := range items.Items {
		if it.ContentDetails != nil {
			ids = append(ids, it.ContentDetails.VideoId)
		}
	}
	if len(ids) == 0 {
		fmt.Fprintln(e.stdout, "no videos")
		return nil
	}
	vs, err := svc.Videos.List([]string{"snippet", "status"}).Id(strings.Join(ids, ",")).Context(ctx).Do()
	if err != nil {
		return fmt.Errorf("list videos: %w", err)
	}
	fmt.Fprintln(e.stdout, "id\ttitle\tprivacy\tupload status")
	for _, v := range vs.Items {
		var t, p, u string
		if v.Snippet != nil {
			t = v.Snippet.Title
		}
		if v.Status != nil {
			p, u = v.Status.PrivacyStatus, v.Status.UploadStatus
		}
		fmt.Fprintf(e.stdout, "%s\t%s\t%s\t%s\n", v.Id, t, p, u)
	}
	return nil
}
