package voice_test

import (
	"strings"
	"testing"

	"github.com/davidlockwood/ps5_chat/daemon/internal/voice"
)

func TestSonySDPAdapterAppliesOpusAndRoleOverrides(t *testing.T) {
	rawSDP := strings.Join([]string{
		"v=0",
		"o=- 12345 2 IN IP4 127.0.0.1",
		"s=-",
		"t=0 0",
		"m=audio 9 UDP/TLS/RTP/SAVPF 111",
		"a=ice-ufrag:ufrag123",
		"a=ice-pwd:pwd456789012345678901234",
		"a=setup:actpass",
		"a=rtpmap:111 opus/48000/2",
		"a=fmtp:111 minptime=10;useinbandfec=1",
		"",
	}, "\r\n")

	adapted := voice.AdaptSonySDP(rawSDP, voice.SonySDPConfig{
		PreferActiveDTLS: true,
		MaxAverageBitrate: 64000,
	})

	if !strings.Contains(adapted, "a=ice-ufrag:ufrag123") || !strings.Contains(adapted, "a=ice-pwd:pwd456789012345678901234") {
		t.Fatalf("ICE credentials were corrupted:\n%s", adapted)
	}
	if !strings.Contains(adapted, "a=setup:active") {
		t.Fatalf("expected DTLS role override to a=setup:active:\n%s", adapted)
	}
	if !strings.Contains(adapted, "maxaveragebitrate=64000") {
		t.Fatalf("expected Opus maxaveragebitrate override:\n%s", adapted)
	}
}

func TestRepairSonyOfferSDPFixesSwappedConnectionAndSCTP(t *testing.T) {
	sonyOffer := strings.Join([]string{
		"v=0",
		"o=- 1 2 IN IP4 172.30.22.169",
		"s=-",
		"c=IN 172.30.22.169 IP4",
		"t=0 0",
		"m=application 9 DTLS/SCTP 5000",
		"a=sctpmap:5000 webrtc-datachannel 1024",
		"",
	}, "\r\n")

	repaired := voice.RepairSonyOfferSDP(sonyOffer)
	if !strings.Contains(repaired, "c=IN IP4 172.30.22.169") {
		t.Fatalf("expected fixed c=IN IP4 line:\n%s", repaired)
	}
	if !strings.Contains(repaired, "m=application 9 UDP/DTLS/SCTP webrtc-datachannel") {
		t.Fatalf("expected fixed m=application line:\n%s", repaired)
	}
	if !strings.Contains(repaired, "a=sctp-port:5000") {
		t.Fatalf("expected fixed a=sctp-port line:\n%s", repaired)
	}
	renegOffer := "a=rtpmap:111 opus/16000/1\r\na=rtpmap:111 opus/48000/1\r\n"
	repairedReneg := voice.RepairSonyOfferSDP(renegOffer)
	if !strings.Contains(repairedReneg, "a=rtpmap:111 opus/16000/2") || !strings.Contains(repairedReneg, "a=rtpmap:111 opus/48000/2") {
		t.Fatalf("expected opus/16000/1 -> /2 and opus/48000/1 -> /2:\n%s", repairedReneg)
	}
	candOffer := "a=candidate:3 1 udp 2130706431 100-59-227-172-rtcb.np.communication.playstation.net 50049 typ host generation 0 network-cost 0\r\n"
	repairedCand := voice.RepairSonyOfferSDP(candOffer)
	if !strings.Contains(repairedCand, "a=candidate:3 1 udp 2130706431 100.59.227.172 50049 typ host generation 0 network-cost 0") {
		t.Fatalf("expected Sony rtcb hostname candidate rewritten to IPv4:\n%s", repairedCand)
	}
}

func TestMungeSonyAnswerSDPMovesFingerprintAndAddsTrickle(t *testing.T) {
	pionAnswer := strings.Join([]string{
		"v=0",
		"o=- 1 2 IN IP4 0.0.0.0",
		"s=-",
		"t=0 0",
		"a=msid-semantic:WMS *",
		"a=fingerprint:sha-256 AA:BB:CC",
		"a=group:BUNDLE 0 1",
		"m=audio 9 UDP/TLS/RTP/SAVPF 111",
		"c=IN IP4 0.0.0.0",
		"a=mid:0",
		"a=ice-ufrag:abcd",
		"a=ice-pwd:1234567890123456789012",
		"m=application 9 UDP/DTLS/SCTP webrtc-datachannel",
		"c=IN IP4 0.0.0.0",
		"a=mid:1",
		"a=ice-ufrag:abcd",
		"a=ice-pwd:1234567890123456789012",
		"",
	}, "\r\n")

	munged := voice.MungeSonyAnswerSDP(pionAnswer)
	if strings.Count(munged, "a=fingerprint:sha-256 AA:BB:CC") != 2 {
		t.Fatalf("expected fingerprint in both m= sections:\n%s", munged)
	}
	if strings.Count(munged, "a=ice-options:trickle") != 2 {
		t.Fatalf("expected a=ice-options:trickle in both m= sections:\n%s", munged)
	}
	if strings.Index(munged, "a=fingerprint:") < strings.Index(munged, "m=audio") {
		t.Fatalf("expected session-level fingerprint removed:\n%s", munged)
	}
}
