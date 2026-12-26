package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"runtime"
	"time"

	"github.com/web-casa/openbin/pkg/openbinsdk"
)

const version = "0.1.0-phase1"

func main() {
	apiURL := flag.String("api", envOr("OPENBIN_API_PUBLIC_URL", "http://127.0.0.1:18080"), "OpenBin.Store API base URL")
	flag.Parse()

	args := flag.Args()
	if len(args) == 0 || args[0] == "version" {
		fmt.Printf("openbin %s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	client, err := openbinsdk.NewClientWithResponses(*apiURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: invalid API URL: %v\n", err)
		os.Exit(1)
	}

	switch args[0] {
	case "health":
		resp, err := client.GetHealthWithResponse(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		printJSON(resp.JSON200, resp.StatusCode())
	case "search":
		q := ""
		if len(args) > 1 {
			q = args[1]
		}
		resp, err := client.SearchAppsWithResponse(ctx, &openbinsdk.SearchAppsParams{Q: &q})
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		printJSON(resp.JSON200, resp.StatusCode())
	case "info":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "usage: openbin info <slug>")
			os.Exit(2)
		}
		resp, err := client.GetAppWithResponse(ctx, args[1], nil)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		if resp.JSON200 != nil {
			printJSON(resp.JSON200, resp.StatusCode())
			return
		}
		printJSON(resp.ApplicationproblemJSON404, resp.StatusCode())
		os.Exit(1)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q (available: version, health, search, info)\n", args[0])
		os.Exit(2)
	}
}

func printJSON(v any, status int) {
	if v == nil {
		fmt.Fprintf(os.Stderr, "empty response (status %d)\n", status)
		os.Exit(1)
	}
	b, _ := json.MarshalIndent(v, "", "  ")
	fmt.Println(string(b))
}

func envOr(k, fallback string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return fallback
}
