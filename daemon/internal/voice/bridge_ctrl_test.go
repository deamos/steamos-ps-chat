package voice

import (
	"encoding/json"
	"testing"
)

func TestParsePeerChannelLabel(t *testing.T) {
	pid, ch, ok := parsePeerChannelLabel("11111111-2222-3333-4444-555555555555_0")
	if !ok || pid != "11111111-2222-3333-4444-555555555555" || ch != 0 {
		t.Fatalf("got (%q, %d, %v)", pid, ch, ok)
	}
	if _, _, ok := parsePeerChannelLabel("bridge"); ok {
		t.Fatal("expected bridge label not to parse as peer channel")
	}
}

func TestBuildUserTablePayload(t *testing.T) {
	bc := &bridgeController{
		meta: SelfPeerMeta{
			PeerID:         "peer-self",
			AccountID:      "1234567890",
			DeviceUniqueID: "duid-abc",
			Platform:       100001,
		},
	}
	raw := bc.buildUserTableLocked(1)
	if len(raw) == 0 {
		t.Fatal("expected non-empty user_table_updated payload")
	}
	var decoded struct {
		Type         string `json:"type"`
		GlobalSeqNum int    `json:"global_seq_num"`
		Peer         struct {
			PeerID                  string `json:"peer_id"`
			BridgePeerID            string `json:"bridge_peer_id"`
			MirandaSignalingVersion int    `json:"miranda_signaling_version"`
		} `json:"peer"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded.Type != "user_table_updated" || decoded.GlobalSeqNum != 1 {
		t.Fatalf("unexpected envelope: %+v", decoded)
	}
	if decoded.Peer.PeerID != "duid-abc" || decoded.Peer.BridgePeerID != "peer-self" || decoded.Peer.MirandaSignalingVersion != 2 {
		t.Fatalf("unexpected peer: %+v", decoded.Peer)
	}
}

func TestParticipantRoleAndChannelOptions(t *testing.T) {
	if r := participantRole("aaa-device", "zzz-device"); r != 1 {
		t.Fatalf("expected role 1, got %d", r)
	}
	if r := participantRole("zzz-device", "aaa-device"); r != 2 {
		t.Fatalf("expected role 2, got %d", r)
	}
	opts := bridgeChannelOptions(1, 0)
	if opts.Ordered == nil || !*opts.Ordered || opts.MaxRetransmits == nil || *opts.MaxRetransmits != 0 {
		t.Fatalf("unexpected opts for type 1: %+v", opts)
	}
	optsUnordered := bridgeChannelOptions(130, 500)
	if optsUnordered.Ordered == nil || *optsUnordered.Ordered || optsUnordered.MaxPacketLifeTime == nil || *optsUnordered.MaxPacketLifeTime != 500 {
		t.Fatalf("unexpected opts for type 130: %+v", optsUnordered)
	}
}

func TestDecodePartyMembersHandlesArrayAndPlayersObject(t *testing.T) {
	arr := []byte(`[{"accountId":"1","deviceUniqueId":"d1","platform":"MOBILE_APP"}]`)
	if got := decodePartyMembers(arr); len(got) != 1 || got[0].DeviceUniqueID != "d1" || !isMobilePlatform(got[0].Platform) {
		t.Fatalf("array decode failed: %+v", got)
	}
	obj := []byte(`{"players":[{"accountId":"2","deviceUniqueId":"d2","platform":100001}]}`)
	if got := decodePartyMembers(obj); len(got) != 1 || got[0].DeviceUniqueID != "d2" || !isMobilePlatform(got[0].Platform) {
		t.Fatalf("object decode failed: %+v", got)
	}
}
