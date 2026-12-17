// Command spikelive is a small tool for a manual verification run against the
// real video service: sign in, upload, wait for processing, list and delete.
//
//	spikelive auth   -secret client_secret.json -token token.json [-open]
//	spikelive upload -secret client_secret.json -token token.json -file video.mp4 -state state.json [-chunk 8MiB]
//	spikelive wait   -secret client_secret.json -token token.json -video ID [-interval 15s]
//	spikelive delete -secret client_secret.json -token token.json -video ID -yes
//	spikelive list   -secret client_secret.json -token token.json
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"
)

// env holds the parts a test replaces.
type env struct {
	stdout, stderr io.Writer
	// client returns an authorized HTTP client.
	client func(ctx context.Context, secret, token string) (*http.Client, error)
	// uploadBase and apiEndpoint override the service origins when set.
	uploadBase  string
	apiEndpoint string
	// authTimeout overrides the callback wait in tests.
	authTimeout time.Duration
	openURL     func(string) error
	onAuthURL   func(string)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	e := &env{stdout: os.Stdout, stderr: os.Stderr, client: func(ctx context.Context, s, t string) (*http.Client, error) {
		return authClient(ctx, s, t)
	}}
	if err := run(ctx, e, os.Args[1:]); err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stderr, "spikelive:", err)
		}
		os.Exit(1)
	}
}

const usage = `usage:
  spikelive auth   -secret <client_secret.json> -token <token.json> [-open]
  spikelive upload -secret <client_secret.json> -token <token.json> -file <path> -state <path> [-chunk 8MiB]
  spikelive wait   -secret <client_secret.json> -token <token.json> -video <id> [-interval 15s]
  spikelive delete -secret <client_secret.json> -token <token.json> -video <id> -yes
  spikelive list   -secret <client_secret.json> -token <token.json>`

func run(ctx context.Context, e *env, args []string) error {
	if len(args) == 0 {
		fmt.Fprintln(e.stderr, usage)
		return errors.New("missing subcommand")
	}
	switch args[0] {
	case "auth":
		return cmdAuth(ctx, e, args[1:])
	case "upload":
		return cmdUpload(ctx, e, args[1:])
	case "wait":
		return cmdWait(ctx, e, args[1:])
	case "delete":
		return cmdDelete(ctx, e, args[1:])
	case "list":
		return cmdList(ctx, e, args[1:])
	case "-h", "-help", "--help", "help":
		fmt.Fprintln(e.stdout, usage)
		return nil
	}
	fmt.Fprintln(e.stderr, usage)
	return fmt.Errorf("unknown subcommand %q", args[0])
}

func newFlags(e *env, name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	return fs
}

func need(vals map[string]string) error {
	for _, k := range []string{"secret", "token", "file", "state", "video"} {
		if v, ok := vals[k]; ok && v == "" {
			return fmt.Errorf("-%s is required", k)
		}
	}
	return nil
}

// parseSize reads "8MiB", "256KiB", "1GiB" or a plain byte count.
func parseSize(s string) (int64, error) {
	s = strings.TrimSpace(s)
	mult := int64(1)
	for suf, m := range map[string]int64{"KiB": 1 << 10, "MiB": 1 << 20, "GiB": 1 << 30} {
		if strings.HasSuffix(s, suf) {
			s, mult = strings.TrimSuffix(s, suf), m
			break
		}
	}
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("invalid size %q", s)
	}
	return n * mult, nil
}
