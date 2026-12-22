package main

import (
	"context"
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
		fmt.Fprintln(os.Stderr, "usage: psn-spike <auth|token> [flags]")
		os.Exit(2)
	}

	cacheDir, err := os.UserCacheDir()
	if err != nil {
		cacheDir = os.TempDir()
	}
	vaultDir := filepath.Join(cacheDir, "ps5-chat-spike")
	v, err := vault.New(vaultDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "vault init failed: %v\n", err)
		os.Exit(1)
	}

	am := psn.NewAuthManager(v, psn.NewHTTPClient(nil), psn.DefaultAuthBaseURL)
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
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q\n", os.Args[1])
		os.Exit(2)
	}
}
