package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/davidlockwood/ps5_chat/daemon/internal/audio"
	"github.com/davidlockwood/ps5_chat/daemon/internal/ipc"
	"github.com/davidlockwood/ps5_chat/daemon/internal/psn"
	"github.com/davidlockwood/ps5_chat/daemon/internal/vault"
	"github.com/davidlockwood/ps5_chat/daemon/internal/voice"
)

func main() {
	settingsDir := flag.String("settings-dir", ".", "directory for encrypted credential vault")
	flag.Parse()

	secret := os.Getenv("PS_CHAT_IPC_SECRET")
	if secret == "" {
		fmt.Fprintln(os.Stderr, "PS_CHAT_IPC_SECRET environment variable is required")
		os.Exit(2)
	}

	v, recovered, err := vault.NewOrRecover(*settingsDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "vault init failed: %v\n", err)
		os.Exit(1)
	}
	if recovered {
		fmt.Fprintln(os.Stderr, "corrupted vault reset cleanly; starting signed out")
	}

	httpClient := psn.NewHTTPClient(nil)
	am := psn.NewAuthManager(v, httpClient, psn.DefaultAuthBaseURL)
	sc := psn.NewSocialClient(am, httpClient, psn.DefaultAPIBaseURL)
	cc := psn.NewChatClient(am, httpClient, psn.DefaultAPIBaseURL)
	var srv *ipc.Server
	seenInvites := make(map[string]struct{})
	es := psn.NewEventStream(psn.EventStreamConfig{
		PollInterval: 15 * time.Second,
		PollFunc: func(ctx context.Context) ([]psn.PushEvent, error) {
			if !am.IsAuthenticated() || (srv != nil && srv.IsDisconnected()) {
				return nil, nil
			}
			var events []psn.PushEvent
			activePartyID := ""
			myOnlineID := ""
			if srv != nil {
				activePartyID = srv.ActivePartyID()
				myOnlineID = srv.MyOnlineID()
			}
			if invites, err := sc.ListPendingInvites(ctx); err == nil {
				current := make(map[string]struct{}, len(invites))
				for _, inv := range invites {
					key := inv.InviteID
					if key == "" {
						key = inv.PartyID
					}
					if key != "" {
						current[key] = struct{}{}
						if _, alreadySeen := seenInvites[key]; alreadySeen {
							continue
						}
						seenInvites[key] = struct{}{}
					}
					if activePartyID != "" && inv.PartyID == activePartyID {
						continue
					}
					if myOnlineID != "" && inv.FromOnlineID != "" && strings.EqualFold(inv.FromOnlineID, myOnlineID) {
						continue
					}
					summary := "New party invitation"
					if inv.FromOnlineID != "" {
						summary = "Invite from " + inv.FromOnlineID
					}
					events = append(events, psn.PushEvent{
						Type:    "party_invite",
						PartyID: inv.PartyID,
						Summary: summary,
						Payload: inv,
					})
				}
				// Prune invites that are no longer pending so re-invites notify again.
				for k := range seenInvites {
					if _, stillPending := current[k]; !stillPending {
						delete(seenInvites, k)
					}
				}
			}
			return events, nil
		},
	})
	pw := audio.NewPipeWireBridge(nil)
	ve := voice.NewEngine(voice.EngineConfig{
		AudioBridge: pw,
		Signaler:    voice.NewSonyRTCSignaler(am, httpClient, psn.DefaultAPIBaseURL),
	})
	defer ve.Close()

	srv = ipc.NewServer(ipc.Deps{
		Secret:      secret,
		SettingsDir: *settingsDir,
		Auth:        am,
		Social:      sc,
		Chat:        cc,
		Events:      es,
		Voice:       ve,
		Audio:       pw,
	})
	defer srv.Close()

	eventsCtx, stopEvents := context.WithCancel(context.Background())
	defer stopEvents()
	srv.StartEvents(eventsCtx)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintf(os.Stderr, "listen loopback failed: %v\n", err)
		os.Exit(1)
	}

	tcpAddr := ln.Addr().(*net.TCPAddr)
	banner, _ := json.Marshal(map[string]int{"port": tcpAddr.Port})
	fmt.Println(string(banner))

	// Run optional settings.json auto-auth asynchronously so the IPC banner is emitted immediately.
	if !am.IsAuthenticated() {
		cfg, _ := psn.ReadSettingsFile(*settingsDir)
		if !cfg.Disconnected && !cfg.LoggedOut {
			go func() {
				ctx, cancel := context.WithTimeout(eventsCtx, 10*time.Second)
				defer cancel()
				_, _ = am.TryAuthFromSettingsFile(ctx, *settingsDir)
			}()
		}
	}

	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		stopEvents()
		srv.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		go func() { _ = ve.Leave(ctx) }()
		_ = httpSrv.Shutdown(ctx)
	}()

	if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "ipc server error: %v\n", err)
		os.Exit(1)
	}
}
