package voice

import (
	"fmt"
	"strings"
)

type SonySDPConfig struct {
	PreferActiveDTLS  bool
	MaxAverageBitrate int
}

// AdaptSonySDP applies isolated Sony SFU WebRTC SDP compatibility overrides
// (Opus fmtp bitrate and DTLS setup role) without touching ICE credentials.
func AdaptSonySDP(rawSDP string, cfg SonySDPConfig) string {
	lineEnding := "\r\n"
	if !strings.Contains(rawSDP, "\r\n") {
		lineEnding = "\n"
	}
	lines := strings.Split(strings.ReplaceAll(rawSDP, "\r\n", "\n"), "\n")

	opusPayloadType := ""
	for _, l := range lines {
		if strings.HasPrefix(l, "a=rtpmap:") && strings.Contains(strings.ToLower(l), "opus/48000") {
			rest := strings.TrimPrefix(l, "a=rtpmap:")
			fields := strings.Fields(rest)
			if len(fields) > 0 {
				opusPayloadType = fields[0]
			}
		}
	}

	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if cfg.PreferActiveDTLS && l == "a=setup:actpass" {
			l = "a=setup:active"
		}
		if cfg.MaxAverageBitrate > 0 && opusPayloadType != "" && strings.HasPrefix(l, "a=fmtp:"+opusPayloadType+" ") {
			if !strings.Contains(l, "maxaveragebitrate=") {
				l = fmt.Sprintf("%s;maxaveragebitrate=%d", l, cfg.MaxAverageBitrate)
			}
		}
		out = append(out, l)
	}
	return strings.Join(out, lineEnding)
}
