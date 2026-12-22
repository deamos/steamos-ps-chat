package voice_test

import (
	"testing"

	"github.com/davidlockwood/ps5_chat/daemon/internal/voice"
	"github.com/pion/stun/v4"
)

func TestPatchSTUNWithGoogNetworkInfoPreservesIntegrity(t *testing.T) {
	pwd := "sony-remote-ice-pwd-123456"
	msg, err := stun.Build(
		stun.TransactionID,
		stun.BindingRequest,
		stun.NewUsername("remote:local"),
		stun.NewShortTermIntegrity(pwd),
		stun.Fingerprint,
	)
	if err != nil {
		t.Fatalf("stun.Build: %v", err)
	}

	patched := voice.PatchSTUNWithGoogNetworkInfo(msg.Raw, pwd)

	var decoded stun.Message
	decoded.Raw = patched
	if err := decoded.Decode(); err != nil {
		t.Fatalf("Decode patched STUN: %v", err)
	}
	val, err := decoded.Get(stun.AttrType(0xC057))
	if err != nil {
		t.Fatalf("missing GOOG-NETWORK-INFO (0xC057): %v", err)
	}
	if len(val) != 4 || val[0] != 0 || val[1] != 1 || val[2] != 0 || val[3] != 0 {
		t.Fatalf("GOOG-NETWORK-INFO = %v, want [0 1 0 0]", val)
	}
	if err := stun.NewShortTermIntegrity(pwd).Check(&decoded); err != nil {
		t.Fatalf("MESSAGE-INTEGRITY invalid after patch: %v", err)
	}
	if err := stun.Fingerprint.Check(&decoded); err != nil {
		t.Fatalf("FINGERPRINT invalid after patch: %v", err)
	}
}
