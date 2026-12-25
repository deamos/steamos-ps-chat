package voice

import (
	"fmt"
	"net"
	"regexp"
	"strings"
)

var (
	reSwappedConn  = regexp.MustCompile(`(?m)^c=IN (\S+) (IP4|IP6)(\r?)$`)
	reOldSCTPM     = regexp.MustCompile(`(?m)^(m=application \d+) DTLS/SCTP \d+(\r?)$`)
	reOldSCTPMap   = regexp.MustCompile(`(?m)^a=sctpmap:(\d+) webrtc-datachannel(?: \d+)?(\r?)$`)
	reOpusSony     = regexp.MustCompile(`(?mi)^(a=rtpmap:\d+ opus/(?:48000|16000))/1(\r?)$`)
	reSonyCandHost = regexp.MustCompile(`(?m)^(a=candidate:\S+\s+\d+\s+\S+\s+\d+\s+)(\d{1,3})-(\d{1,3})-(\d{1,3})-(\d{1,3})-rtcb\.np\.communication\.playstation\.net(\s+\d+\s+typ\s+)`)
	reGroupLS      = regexp.MustCompile(`(?m)^a=group:LS[^\r\n]*\r?\n`)
	reIce2         = regexp.MustCompile(`(?m)^a=ice-options:ice2 `)
	reEndCand      = regexp.MustCompile(`(?m)^a=end-of-candidates\r?\n`)
	reMsidStar     = regexp.MustCompile(`(?m)^a=msid-semantic:WMS \*`)
)

// RepairSonyOfferSDP fixes Sony rtcBridge's non-RFC SDP quirks before pion/sdp unmarshaling:
// - swapped `c=IN <ip> IP4` -> `c=IN IP4 <ip>`
// - legacy `m=application <port> DTLS/SCTP <n>` -> `UDP/DTLS/SCTP webrtc-datachannel`
// - legacy `a=sctpmap:<port> webrtc-datachannel ...` -> `a=sctp-port:<port>`
// - hostname ICE candidates like `100-59-227-172-rtcb.np.communication.playstation.net` -> `100.59.227.172`
func RepairSonyOfferSDP(rawSDP string) string {
	s := reSwappedConn.ReplaceAllString(rawSDP, "c=IN $2 $1$3")
	s = reOldSCTPM.ReplaceAllString(s, "$1 UDP/DTLS/SCTP webrtc-datachannel$2")
	s = reOldSCTPMap.ReplaceAllString(s, "a=sctp-port:$1$2")
	// Keep Sony's native opus/16000 clock rate intact (matching PartyBridge) while
	// normalizing /1 -> /2 channels for RFC 7587 / pion codec matching.
	s = reOpusSony.ReplaceAllString(s, "$1/2$2")
	s = reSonyCandHost.ReplaceAllStringFunc(s, func(match string) string {
		parts := reSonyCandHost.FindStringSubmatch(match)
		if len(parts) != 7 {
			return match
		}
		ipStr := parts[2] + "." + parts[3] + "." + parts[4] + "." + parts[5]
		if parsed := net.ParseIP(ipStr); parsed == nil || parsed.To4() == nil {
			return match
		}
		return parts[1] + ipStr + parts[6]
	})
	return s
}

// MungeSonyAnswerSDP normalizes pion's Answer SDP to match Chrome/werift for Sony's rtcBridge:
// - strips a=group:LS, a=end-of-candidates, and ice2 token
// - normalizes a=msid-semantic:WMS * -> a=msid-semantic: WMS
// - moves session-level a=fingerprint into every m= section (matching Chrome/werift)
// - ensures a=ice-options:trickle is present after a=ice-pwd
func MungeSonyAnswerSDP(rawSDP string) string {
	s := reGroupLS.ReplaceAllString(rawSDP, "")
	s = reIce2.ReplaceAllString(s, "a=ice-options:")
	s = reEndCand.ReplaceAllString(s, "")
	s = reMsidStar.ReplaceAllString(s, "a=msid-semantic: WMS")

	lineEnding := "\r\n"
	if !strings.Contains(s, "\r\n") {
		lineEnding = "\n"
	}
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")

	sessionFP := ""
	inMedia := false
	for _, l := range lines {
		if strings.HasPrefix(l, "m=") {
			inMedia = true
		}
		if !inMedia && strings.HasPrefix(l, "a=fingerprint:") {
			sessionFP = l
		}
	}

	out := make([]string, 0, len(lines)+8)
	inMedia = false
	for i, l := range lines {
		if strings.HasPrefix(l, "m=") {
			inMedia = true
		}
		if !inMedia && sessionFP != "" && l == sessionFP {
			continue
		}
		out = append(out, l)
		if inMedia && strings.HasPrefix(l, "a=ice-pwd:") {
			nextHasIceOpts := i+1 < len(lines) && strings.HasPrefix(lines[i+1], "a=ice-options:")
			if !nextHasIceOpts {
				out = append(out, "a=ice-options:trickle")
			}
			if sessionFP != "" {
				out = append(out, sessionFP)
			}
		}
	}
	return strings.Join(out, lineEnding)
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
