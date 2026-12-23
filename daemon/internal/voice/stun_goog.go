package voice

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"log"
	"net"
	"regexp"
	"sync"
	"sync/atomic"

	"github.com/pion/stun/v4"
	"github.com/pion/transport/v5"
	"github.com/pion/transport/v5/stdnet"
)

const iceAlpha = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

// randIceToken generates a random alphanumeric ICE credential token (e.g. 4-char
// ufrag and 22-char pwd matching Chrome/werift lengths for Sony rtcBridge).
func randIceToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = iceAlpha[int(b[i])%len(iceAlpha)]
	}
	return string(b)
}

const attrGoogNetworkInfo stun.AttrType = 0xC057 // 49239

var (
	reIcePwd   = regexp.MustCompile(`(?m)^a=ice-pwd:(\S+)`)
	reIceUfrag = regexp.MustCompile(`(?m)^a=ice-ufrag:(\S+)`)
)

func extractRemoteIcePwd(sdp string) string {
	m := reIcePwd.FindStringSubmatch(sdp)
	if len(m) == 2 {
		return m[1]
	}
	return ""
}

func extractIceUfrag(sdp string) string {
	m := reIceUfrag.FindStringSubmatch(sdp)
	if len(m) == 2 {
		return m[1]
	}
	return ""
}

// PatchSTUNWithGoogNetworkInfo injects Sony's expected GOOG-NETWORK-INFO (0xC057)
// attribute into outbound ICE STUN Binding Requests and re-signs MESSAGE-INTEGRITY
// and FINGERPRINT using the remote ice-pwd. Non-STUN or unauthenticated packets pass through.
func PatchSTUNWithGoogNetworkInfo(raw []byte, remoteIcePwd string) []byte {
	if remoteIcePwd == "" || len(raw) < 20 {
		return raw
	}
	if raw[0] != 0x00 || raw[1] != 0x01 || binary.BigEndian.Uint32(raw[4:8]) != 0x2112A442 {
		return raw
	}
	var orig stun.Message
	orig.Raw = append([]byte(nil), raw...)
	if err := orig.Decode(); err != nil {
		return raw
	}
	if !orig.Contains(stun.AttrUsername) || !orig.Contains(stun.AttrMessageIntegrity) {
		return raw
	}
	if orig.Contains(attrGoogNetworkInfo) {
		return raw
	}

	rebuilt := new(stun.Message)
	rebuilt.Type = orig.Type
	rebuilt.TransactionID = orig.TransactionID
	rebuilt.WriteHeader()
	insertedGoog := false
	for _, a := range orig.Attributes {
		if a.Type == stun.AttrMessageIntegrity || a.Type == stun.AttrFingerprint {
			continue
		}
		rebuilt.Add(a.Type, a.Value)
		if a.Type == stun.AttrUsername && !insertedGoog {
			rebuilt.Add(attrGoogNetworkInfo, []byte{0x00, 0x01, 0x00, 0x00})
			insertedGoog = true
		}
	}
	if !insertedGoog {
		rebuilt.Add(attrGoogNetworkInfo, []byte{0x00, 0x01, 0x00, 0x00})
	}
	if err := stun.NewShortTermIntegrity(remoteIcePwd).AddTo(rebuilt); err != nil {
		return raw
	}
	if err := stun.Fingerprint.AddTo(rebuilt); err != nil {
		return raw
	}
	rebuilt.Encode()
	return rebuilt.Raw
}

type googNet struct {
	transport.Net
	mu           sync.RWMutex
	remoteIcePwd string
	localIcePwd  string
	expectedUser string
	patched      atomic.Int64
	stunOK       atomic.Int64
	stunErr      atomic.Int64
	rxTotal      atomic.Int64
	rxReq        atomic.Int64
	rxDtls       atomic.Int64
	txDtls       atomic.Int64
	rxRtp        atomic.Int64
	txRtp        atomic.Int64
	txOk         atomic.Int64
	txErr        atomic.Int64
	lastReqSrc   string
	lastReqDiag  string
	lastPatched  string
	firstDtlsHex string
	secondTxDtls string
	firstRxLen   int
}

func newGoogNet() (*googNet, error) {
	base, err := stdnet.NewNet()
	if err != nil {
		return nil, err
	}
	return &googNet{Net: base}, nil
}

func (g *googNet) SetRemoteIcePwd(pwd string) {
	g.mu.Lock()
	g.remoteIcePwd = pwd
	g.mu.Unlock()
}

func (g *googNet) getRemoteIcePwd() string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.remoteIcePwd
}

func (g *googNet) PatchedCount() int64 { return g.patched.Load() }
func (g *googNet) StunOKCount() int64  { return g.stunOK.Load() }
func (g *googNet) StunErrCount() int64 { return g.stunErr.Load() }
func (g *googNet) RxTotalCount() int64 { return g.rxTotal.Load() }
func (g *googNet) RxReqCount() int64  { return g.rxReq.Load() }
func (g *googNet) RxDtlsCount() int64 { return g.rxDtls.Load() }
func (g *googNet) TxDtlsCount() int64 { return g.txDtls.Load() }
func (g *googNet) FirstDtlsHex() string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.firstDtlsHex
}
func (g *googNet) SecondTxDtlsHex() string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.secondTxDtls
}
func (g *googNet) FirstRxDtlsLen() int {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.firstRxLen
}
func (g *googNet) TxOkCount() int64   { return g.txOk.Load() }
func (g *googNet) TxErrCount() int64  { return g.txErr.Load() }
func (g *googNet) LastReqSrc() string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.lastReqSrc
}
func (g *googNet) LastPatchedDst() string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.lastPatched
}

func (g *googNet) SetLocalIceCreds(localUfrag, localPwd, remoteUfrag string) {
	g.mu.Lock()
	g.localIcePwd = localPwd
	g.expectedUser = localUfrag + ":" + remoteUfrag
	g.mu.Unlock()
}

func (g *googNet) LastReqDiag() string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.lastReqDiag
}

func (g *googNet) recordInbound(p []byte, src string) {
	g.rxTotal.Add(1)
	if len(p) >= 20 && binary.BigEndian.Uint32(p[4:8]) == 0x2112A442 {
		if p[0] == 0x01 && p[1] == 0x01 {
			g.stunOK.Add(1)
		} else if p[0] == 0x01 && p[1] == 0x11 {
			g.stunErr.Add(1)
		} else if p[0] == 0x00 && p[1] == 0x01 {
			n := g.rxReq.Add(1)
			if n == 1 || n == 10 || n == 40 || n == 80 || n == 120 {
				var m stun.Message
				m.Raw = append([]byte(nil), p...)
				diag := "decodeErr"
				if err := m.Decode(); err == nil {
					var u stun.Username
					_ = u.GetFrom(&m)
					g.mu.RLock()
					exp, lpwd := g.expectedUser, g.localIcePwd
					g.mu.RUnlock()
					uMatch := string(u) == exp
					intOK := lpwd != "" && stun.NewShortTermIntegrity(lpwd).Check(&m) == nil
					fpOK := stun.Fingerprint.Check(&m) == nil
					diag = "u=" + string(u) + " exp=" + exp + " int=" + boolStr(intOK) + " fp=" + boolStr(fpOK)
					if uMatch {
						diag = "uMatch=1 int=" + boolStr(intOK) + " fp=" + boolStr(fpOK)
					}
				}
				g.mu.Lock()
				g.lastReqSrc = src
				g.lastReqDiag = diag
				g.mu.Unlock()
			}
		}
	} else if len(p) > 0 && p[0] >= 20 && p[0] <= 63 {
		n := g.rxDtls.Add(1)
		if n <= 4 {
			cut := len(p)
			if cut > 24 {
				cut = 24
			}
			hx := hex.EncodeToString(p[:cut])
			log.Printf("[voice] rxDtls#%d len=%d hex=%s recs=%s", n, len(p), hx, describeDTLSRecords(p))
			if n == 1 {
				g.mu.Lock()
				g.firstDtlsHex = hx
				g.firstRxLen = len(p)
				g.mu.Unlock()
			}
		}
	} else if len(p) >= 12 && p[0] >= 128 && p[0] <= 191 {
		pt := p[1] & 0x7f
		// Exclude RTCP (payload types 72..76 / 200..204)
		if pt < 72 || pt > 76 {
			if n := g.rxRtp.Add(1); n == 1 || n == 50 {
				ssrc := binary.BigEndian.Uint32(p[8:12])
				log.Printf("[voice] rxSRTP#%d pt=%d ssrc=%d len=%d", n, pt, ssrc, len(p))
			}
		}
	}
}

func describeDTLSRecords(p []byte) string {
	var parts []string
	off := 0
	for off+13 <= len(p) && len(parts) < 8 {
		ct := p[off]
		recLen := int(binary.BigEndian.Uint16(p[off+11 : off+13]))
		bodyStart := off + 13
		bodyEnd := bodyStart + recLen
		if bodyEnd > len(p) {
			break
		}
		if ct == 22 && recLen >= 12 {
			ht := p[bodyStart]
			tag := ""
			switch ht {
			case 1:
				tag = "CH"
			case 2:
				// ServerHello: 2B ver + 32B rand + 1B sessIDLen + sessID + 2B cipherSuite
				csTag := ""
				if recLen >= 12+35 {
					sidLen := int(p[bodyStart+12+34])
					csOff := bodyStart + 12 + 35 + sidLen
					if csOff+2 <= bodyEnd {
						csTag = "(" + hex.EncodeToString(p[csOff:csOff+2]) + ")"
					}
				}
				tag = "SH" + csTag
			case 11:
				tag = "Cert"
			case 12:
				// ECDHE ServerKeyExchange: 1B curveType + 2B curve + 1B pubLen + pub + 2B sigAlg
				skeTag := ""
				if recLen >= 12+4 {
					pubLen := int(p[bodyStart+12+3])
					sigOff := bodyStart + 12 + 4 + pubLen
					if sigOff+2 <= bodyEnd {
						skeTag = "(" + hex.EncodeToString(p[bodyStart+12+1:bodyStart+12+3]) + ":" + hex.EncodeToString(p[sigOff:sigOff+2]) + ")"
					}
				}
				tag = "SKE" + skeTag
			case 13:
				// CertificateRequest: log raw body hex (public algorithms list)
				hEnd := bodyEnd
				if hEnd-bodyStart > 64 {
					hEnd = bodyStart + 64
				}
				tag = "CertReq(" + hex.EncodeToString(p[bodyStart+12:hEnd]) + ")"
			case 14:
				tag = "SHD"
			case 15:
				// CertificateVerify: hash & sig alg are bytes 12..13
				if recLen >= 14 {
					tag = "CV(" + hex.EncodeToString(p[bodyStart+12:bodyStart+14]) + ")"
				} else {
					tag = "CV"
				}
			case 16:
				tag = "CKE"
			default:
				tag = "H" + hex.EncodeToString([]byte{ht})
			}
			parts = append(parts, tag)
		} else if ct == 21 && recLen >= 2 {
			parts = append(parts, "Alert("+hex.EncodeToString(p[bodyStart:bodyStart+2])+")")
		} else if ct == 20 {
			parts = append(parts, "CCS")
		} else if ct == 23 {
			parts = append(parts, "App")
		}
		off = bodyEnd
	}
	out := ""
	for i, s := range parts {
		if i > 0 {
			out += ","
		}
		out += s
	}
	return out
}

func boolStr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func (g *googNet) maybePatch(p []byte, dst string) []byte {
	if len(p) >= 20 && binary.BigEndian.Uint32(p[4:8]) == 0x2112A442 {
		if p[0] == 0x01 && p[1] == 0x01 {
			g.txOk.Add(1)
		} else if p[0] == 0x01 && p[1] == 0x11 {
			g.txErr.Add(1)
		}
	} else if len(p) > 0 && p[0] >= 20 && p[0] <= 63 {
		n := g.txDtls.Add(1)
		if n <= 3 {
			cut := len(p)
			if cut > 24 {
				cut = 24
			}
			hx := hex.EncodeToString(p[:cut])
			log.Printf("[voice] txDtls#%d len=%d hex=%s", n, len(p), hx)
			if n == 2 {
				g.mu.Lock()
				g.secondTxDtls = hx
				g.mu.Unlock()
			}
		}
	} else if len(p) >= 12 && p[0] >= 128 && p[0] <= 191 {
		pt := p[1] & 0x7f
		if pt < 72 || pt > 76 {
			if n := g.txRtp.Add(1); n == 1 || n == 50 {
				ssrc := binary.BigEndian.Uint32(p[8:12])
				log.Printf("[voice] txSRTP#%d pt=%d ssrc=%d len=%d", n, pt, ssrc, len(p))
			}
		}
	}
	patched := PatchSTUNWithGoogNetworkInfo(p, g.getRemoteIcePwd())
	if len(patched) != len(p) {
		g.patched.Add(1)
		if dst != "" {
			g.mu.Lock()
			g.lastPatched = dst
			g.mu.Unlock()
		}
	}
	return patched
}

func (g *googNet) ListenUDP(network string, locAddr *net.UDPAddr) (transport.UDPConn, error) {
	c, err := g.Net.ListenUDP(network, locAddr)
	if err != nil {
		return nil, err
	}
	return &googUDPConn{UDPConn: c, parent: g}, nil
}

func (g *googNet) ListenPacket(network string, address string) (net.PacketConn, error) {
	c, err := g.Net.ListenPacket(network, address)
	if err != nil {
		return nil, err
	}
	return &googPacketConn{PacketConn: c, parent: g}, nil
}

type googUDPConn struct {
	transport.UDPConn
	parent *googNet
}

func (c *googUDPConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	dst := ""
	if addr != nil {
		dst = addr.String()
	}
	patched := c.parent.maybePatch(p, dst)
	n, err := c.UDPConn.WriteTo(patched, addr)
	if err != nil {
		return n, err
	}
	return len(p), nil
}

func (c *googUDPConn) WriteToUDP(p []byte, addr *net.UDPAddr) (int, error) {
	dst := ""
	if addr != nil {
		dst = addr.String()
	}
	patched := c.parent.maybePatch(p, dst)
	n, err := c.UDPConn.WriteToUDP(patched, addr)
	if err != nil {
		return n, err
	}
	return len(p), nil
}

func (c *googUDPConn) ReadFrom(p []byte) (int, net.Addr, error) {
	n, addr, err := c.UDPConn.ReadFrom(p)
	if err == nil && n > 0 {
		src := ""
		if addr != nil {
			src = addr.String()
		}
		c.parent.recordInbound(p[:n], src)
	}
	return n, addr, err
}

func (c *googUDPConn) ReadFromUDP(p []byte) (int, *net.UDPAddr, error) {
	n, addr, err := c.UDPConn.ReadFromUDP(p)
	if err == nil && n > 0 {
		src := ""
		if addr != nil {
			src = addr.String()
		}
		c.parent.recordInbound(p[:n], src)
	}
	return n, addr, err
}

type googPacketConn struct {
	net.PacketConn
	parent *googNet
}

func (c *googPacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	n, addr, err := c.PacketConn.ReadFrom(p)
	if err == nil && n > 0 {
		src := ""
		if addr != nil {
			src = addr.String()
		}
		c.parent.recordInbound(p[:n], src)
	}
	return n, addr, err
}

func (c *googPacketConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	dst := ""
	if addr != nil {
		dst = addr.String()
	}
	patched := c.parent.maybePatch(p, dst)
	n, err := c.PacketConn.WriteTo(patched, addr)
	if err != nil {
		return n, err
	}
	return len(p), nil
}
