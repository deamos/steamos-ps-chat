package voice

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	reSwappedConn = regexp.MustCompile(`(?m)^c=IN (\S+) (IP4|IP6)(\r?)$`)
	reOldSCTPM    = regexp.MustCompile(`(?m)^(m=application \d+) DTLS/SCTP \d+(\r?)$`)
	reOldSCTPMap  = regexp.MustCompile(`(?m)^a=sctpmap:(\d+) webrtc-datachannel(?: \d+)?(\r?)$`)
	reOpusMono    = regexp.MustCompile(`(?mi)^(a=rtpmap:\d+ opus)/48000/1(\r?)$`)
	reGroupLS     = regexp.MustCompile(`(?m)^a=group:LS[^\r\n]*\r?\n`)
	reIce2        = regexp.MustCompile(`(?m)^a=ice-options:ice2 `)
	reEndCand     = regexp.MustCompile(`(?m)^a=end-of-candidates\r?\n`)
	reMsidStar    = regexp.MustCompile(`(?m)^a=msid-semantic:WMS \*`)
)

// RepairSonyOfferSDP fixes Sony rtcBridge's non-RFC SDP quirks before pion/sdp unmarshaling:
// - swapped `c=IN <ip> IP4` -> `c=IN IP4 <ip>`
// - legacy `m=application <port> DTLS/SCTP <n>` -> `UDP/DTLS/SCTP webrtc-datachannel`
// - legacy `a=sctpmap:<port> webrtc-datachannel ...` -> `a=sctp-port:<port>`
func RepairSonyOfferSDP(rawSDP string) string {
	s := reSwappedConn.ReplaceAllString(rawSDP, "c=IN $2 $1$3")
	s = reOldSCTPM.ReplaceAllString(s, "$1 UDP/DTLS/SCTP webrtc-datachannel$2")
	s = reOldSCTPMap.ReplaceAllString(s, "a=sctp-port:$1$2")
	s = reOpusMono.ReplaceAllString(s, "$1/48000/2$2")
	return s
}

// MungeSonyAnswerSDP strips SDP lines Sony's rtcBridge rejects in Answer SDPs.
func MungeSonyAnswerSDP(rawSDP string) string {
	s := reGroupLS.ReplaceAllString(rawSDP, "")
	s = reIce2.ReplaceAllString(s, "a=ice-options:")
	s = reEndCand.ReplaceAllString(s, "")
	s = reMsidStar.ReplaceAllString(s, "a=msid-semantic: WMS")
	return s
}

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
