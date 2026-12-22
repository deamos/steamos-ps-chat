package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/davidlockwood/ps5_chat/daemon/internal/psn"
	"github.com/davidlockwood/ps5_chat/daemon/internal/vault"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: psn-spike <auth|token|friends|parties|set-status|threads|send> [flags]")
		os.Exit(2)
	}

	cacheDir, err := os.UserCacheDir()
	if err != nil {
		cacheDir = os.TempDir()
	}
	vaultDir := filepath.Join(cacheDir, "ps5-chat-spike")
	v, _, err := vault.NewOrRecover(vaultDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "vault init failed: %v\n", err)
		os.Exit(1)
	}

	httpClient := psn.NewHTTPClient(nil)
	am := psn.NewAuthManager(v, httpClient, psn.DefaultAuthBaseURL)
	sc := psn.NewSocialClient(am, httpClient, psn.DefaultAPIBaseURL)
	cc := psn.NewChatClient(am, httpClient, psn.DefaultAPIBaseURL)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	switch os.Args[1] {
	case "auth":
		fs := flag.NewFlagSet("auth", flag.ExitOnError)
		npsso := fs.String("npsso", "", "64-char PSN npsso token (use a burner account)")
		_ = fs.Parse(os.Args[2:])
		creds, err := am.ExchangeNPSSO(ctx, *npsso)
		if err != nil {
			fmt.Fprintf(os.Stderr, "auth failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("authenticated successfully; token expires at %s\n", creds.ExpiresAt.Format(time.RFC3339))
	case "token":
		tok, err := am.AccessToken(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "token failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("valid access token loaded (len=%d)\n", len(tok))
	case "friends":
		out, err := sc.ListOnlineFriends(ctx)
		printResult(out, err)
	case "parties":
		out, err := sc.ListOpenParties(ctx)
		printResult(out, err)
	case "set-status":
		fs := flag.NewFlagSet("set-status", flag.ExitOnError)
		st := fs.String("status", "online", "online|busy|offline")
		_ = fs.Parse(os.Args[2:])
		err := sc.SetOnlineStatus(ctx, psn.OnlineStatus(*st))
		printResult(map[string]string{"status": *st}, err)
	case "threads":
		out, err := cc.ListThreads(ctx)
		printResult(out, err)
	case "send":
		fs := flag.NewFlagSet("send", flag.ExitOnError)
		group := fs.String("group", "", "group ID")
		text := fs.String("text", "", "message body")
		_ = fs.Parse(os.Args[2:])
		err := cc.SendMessage(ctx, *group, *text)
		printResult(map[string]string{"sent": *text}, err)
	case "raw":
		fs := flag.NewFlagSet("raw", flag.ExitOnError)
		method := fs.String("method", "GET", "HTTP method")
		path := fs.String("path", "", "API path under m.np.playstation.com")
		body := fs.String("body", "", "optional JSON body")
		_ = fs.Parse(os.Args[2:])
		status, respBody, err := sc.RawRequest(ctx, *method, *path, *body)
		if err != nil {
			fmt.Fprintf(os.Stderr, "raw error: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("HTTP %d\n%s\n", status, respBody)
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q\n", os.Args[1])
		os.Exit(2)
	}
}

func printResult(v any, err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	raw, _ := json.MarshalIndent(v, "", "  ")
	fmt.Println(string(raw))
}
