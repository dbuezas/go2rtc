package webrtc

import (
	"testing"
	"time"

	"github.com/pion/rtp"
	pion "github.com/pion/webrtc/v4"
)

// playoutDelayPeers connects a go2rtc server connection to a plain pion
// receiver. negotiate says whether the receiver offers the playout delay
// extension, as Chrome does. It returns the server track and a channel of the
// packets the receiver gets.
func playoutDelayPeers(t *testing.T, negotiate bool) (*Track, uint8, <-chan *rtp.Packet, map[string]int) {
	t.Helper()

	api, err := NewServerAPI("", "", &Filters{Loopback: true, Networks: []string{"udp4"}})
	if err != nil {
		t.Fatal(err)
	}
	pc, err := api.NewPeerConnection(pion.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	conn := NewConn(pc)
	t.Cleanup(func() { _ = conn.Close() })

	m := &pion.MediaEngine{}
	if err = m.RegisterDefaultCodecs(); err != nil {
		t.Fatal(err)
	}
	if negotiate {
		ext := pion.RTPHeaderExtensionCapability{URI: PlayoutDelayURI}
		if err = m.RegisterHeaderExtension(ext, pion.RTPCodecTypeVideo); err != nil {
			t.Fatal(err)
		}
	}
	settings := pion.SettingEngine{}
	settings.SetIncludeLoopbackCandidate(true)
	settings.SetNetworkTypes([]pion.NetworkType{pion.NetworkTypeUDP4})
	remote, err := pion.NewAPI(pion.WithMediaEngine(m), pion.WithSettingEngine(settings)).NewPeerConnection(pion.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = remote.Close() })

	if _, err = remote.AddTransceiverFromKind(pion.RTPCodecTypeVideo, pion.RTPTransceiverInit{
		Direction: pion.RTPTransceiverDirectionRecvonly,
	}); err != nil {
		t.Fatal(err)
	}

	packets := make(chan *rtp.Packet, 100)
	remote.OnTrack(func(track *pion.TrackRemote, _ *pion.RTPReceiver) {
		for {
			packet, _, readErr := track.ReadRTP()
			if readErr != nil {
				return
			}
			select {
			case packets <- packet:
			default:
			}
		}
	})

	// The browser makes the offer, as in the go2rtc WebRTC API.
	offer, err := remote.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	gathered := pion.GatheringCompletePromise(remote)
	if err = remote.SetLocalDescription(offer); err != nil {
		t.Fatal(err)
	}
	<-gathered
	if err = pc.SetRemoteDescription(*remote.LocalDescription()); err != nil {
		t.Fatal(err)
	}

	track := NewTrack("video")
	if _, err = pc.AddTrack(track); err != nil {
		t.Fatal(err)
	}

	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		t.Fatal(err)
	}
	gathered = pion.GatheringCompletePromise(pc)
	if err = pc.SetLocalDescription(answer); err != nil {
		t.Fatal(err)
	}
	<-gathered
	if err = remote.SetRemoteDescription(*pc.LocalDescription()); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for pc.ConnectionState() != pion.PeerConnectionStateConnected {
		if time.Now().After(deadline) {
			t.Fatal("not connected")
		}
		time.Sleep(10 * time.Millisecond)
	}

	ids := map[string]int{}
	var pt uint8
	for _, tr := range pc.GetTransceivers() {
		if codecs := tr.Sender().GetParameters().Codecs; len(codecs) > 0 {
			pt = uint8(codecs[0].PayloadType)
		}
		for _, ext := range tr.Sender().GetParameters().HeaderExtensions {
			ids[ext.URI] = ext.ID
		}
	}
	return track, pt, packets, ids
}

func firstPacket(t *testing.T, track *Track, pt uint8, packets <-chan *rtp.Packet) *rtp.Packet {
	t.Helper()
	for i := 0; i < 50; i++ {
		_ = track.WriteRTP(pt, &rtp.Packet{
			Header:  rtp.Header{Version: 2, Timestamp: uint32(i) * 3000},
			Payload: []byte{0x65, 1, 2, 3},
		})
		select {
		case packet := <-packets:
			return packet
		case <-time.After(100 * time.Millisecond):
		}
	}
	t.Fatal("no packet received")
	return nil
}

func TestPlayoutDelayIsSentWhenNegotiated(t *testing.T) {
	track, pt, packets, ids := playoutDelayPeers(t, true)

	id, ok := ids[PlayoutDelayURI]
	if !ok {
		t.Fatalf("extension not negotiated: %v", ids)
	}

	packet := firstPacket(t, track, pt, packets)
	payload := packet.GetExtension(uint8(id))
	if payload == nil {
		t.Fatalf("packet has no playout delay extension: %v", packet.Header)
	}
	var got rtp.PlayoutDelayExtension
	if err := got.Unmarshal(payload); err != nil {
		t.Fatal(err)
	}
	if got != playoutDelay {
		t.Fatalf("playout delay = %+v, want %+v", got, playoutDelay)
	}
}

func TestPlayoutDelayIsNotSentWhenNotNegotiated(t *testing.T) {
	track, pt, packets, ids := playoutDelayPeers(t, false)

	if _, ok := ids[PlayoutDelayURI]; ok {
		t.Fatalf("extension negotiated without the remote offering it: %v", ids)
	}

	packet := firstPacket(t, track, pt, packets)
	for _, id := range packet.GetExtensionIDs() {
		if payload := packet.GetExtension(id); len(payload) == 3 {
			t.Fatalf("unexpected 3-byte extension %d: %v", id, payload)
		}
	}
}
