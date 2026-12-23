package audio_test

import (
	"bytes"
	"testing"

	"github.com/davidlockwood/ps5_chat/daemon/internal/audio"
)

func TestGenerateChimePCMDiffersForJoinAndLeave(t *testing.T) {
	joinPCM := audio.GenerateChimePCM(audio.ChimeJoin)
	leavePCM := audio.GenerateChimePCM(audio.ChimeLeave)

	if len(joinPCM) == 0 || len(joinPCM) != len(leavePCM) {
		t.Fatalf("unexpected PCM sizes: join=%d leave=%d", len(joinPCM), len(leavePCM))
	}
	if bytes.Equal(joinPCM, leavePCM) {
		t.Fatalf("expected join and leave chimes to have distinct waveforms")
	}
}
