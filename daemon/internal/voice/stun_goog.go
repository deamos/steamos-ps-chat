package voice

import (
	"encoding/binary"
	"net"
	"regexp"
	"sync"
	"sync/atomic"

	"github.com/pion/stun/v4"
	"github.com/pion/transport/v5"
	"github.com/pion/transport/v5/stdnet"
)

const attrGoogNetworkInfo stun.AttrType = 0xC057 // 49239

var reIcePwd = regexp.MustCompile(`(?m)^a=ice-pwd:(\S+)`)

func extractRemoteIcePwd(sdp string) string {
	m := reIcePwd.FindStringSubmatch(sdp)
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
	for _, a := range orig.Attributes {
		if a.Type == stun.AttrMessageIntegrity || a.Type == stun.AttrFingerprint {
			continue
		}
		rebuilt.Add(a.Type, a.Value)
	}
	rebuilt.Add(attrGoogNetworkInfo, []byte{0x00, 0x01, 0x00, 0x00})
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
	patched      atomic.Int64
	stunOK       atomic.Int64
	stunErr      atomic.Int64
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

func (g *googNet) recordInbound(p []byte) {
	if len(p) >= 20 && binary.BigEndian.Uint32(p[4:8]) == 0x2112A442 {
		if p[0] == 0x01 && p[1] == 0x01 {
			g.stunOK.Add(1)
		} else if p[0] == 0x01 && p[1] == 0x11 {
			g.stunErr.Add(1)
		}
	}
}

func (g *googNet) maybePatch(p []byte) []byte {
	patched := PatchSTUNWithGoogNetworkInfo(p, g.getRemoteIcePwd())
	if len(patched) != len(p) {
		g.patched.Add(1)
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
	patched := c.parent.maybePatch(p)
	n, err := c.UDPConn.WriteTo(patched, addr)
	if err != nil {
		return n, err
	}
	return len(p), nil
}

func (c *googUDPConn) WriteToUDP(p []byte, addr *net.UDPAddr) (int, error) {
	patched := c.parent.maybePatch(p)
	n, err := c.UDPConn.WriteToUDP(patched, addr)
	if err != nil {
		return n, err
	}
	return len(p), nil
}

func (c *googUDPConn) ReadFrom(p []byte) (int, net.Addr, error) {
	n, addr, err := c.UDPConn.ReadFrom(p)
	if err == nil && n > 0 {
		c.parent.recordInbound(p[:n])
	}
	return n, addr, err
}

func (c *googUDPConn) ReadFromUDP(p []byte) (int, *net.UDPAddr, error) {
	n, addr, err := c.UDPConn.ReadFromUDP(p)
	if err == nil && n > 0 {
		c.parent.recordInbound(p[:n])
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
		c.parent.recordInbound(p[:n])
	}
	return n, addr, err
}

func (c *googPacketConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	patched := c.parent.maybePatch(p)
	n, err := c.PacketConn.WriteTo(patched, addr)
	if err != nil {
		return n, err
	}
	return len(p), nil
}
