package webrtc

import (
	"github.com/pion/interceptor"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

// PlayoutDelayURI is the RTP header extension that tells the receiver how long
// it may buffer video before rendering it.
// https://webrtc.googlesource.com/src/+/main/docs/native-code/rtp-hdrext/playout-delay/README.md
const PlayoutDelayURI = "http://www.webrtc.org/experiments/rtp-hdrext/playout-delay"

// playoutDelay is the value go2rtc asks for: render every frame as soon as it
// is decoded. Without it Chrome grows its video jitter buffer after a few
// large keyframes (about 500 ms for a 720p camera on Wi-Fi) and never shrinks
// it again. With it a late frame shows as a short stutter instead.
var playoutDelay = rtp.PlayoutDelayExtension{MinDelay: 0, MaxDelay: 0}

func configurePlayoutDelay(m *webrtc.MediaEngine, i *interceptor.Registry) error {
	ext := webrtc.RTPHeaderExtensionCapability{URI: PlayoutDelayURI}
	if err := m.RegisterHeaderExtension(ext, webrtc.RTPCodecTypeVideo); err != nil {
		return err
	}
	i.Add(&playoutDelayFactory{})
	return nil
}

type playoutDelayFactory struct{}

func (f *playoutDelayFactory) NewInterceptor(string) (interceptor.Interceptor, error) {
	return &playoutDelayInterceptor{}, nil
}

// playoutDelayInterceptor adds the playout delay extension to every packet of
// a local stream, when the remote side negotiated it. Only video streams can
// negotiate it, because the extension is registered for video only.
type playoutDelayInterceptor struct {
	interceptor.NoOp
}

func (p *playoutDelayInterceptor) BindLocalStream(info *interceptor.StreamInfo, writer interceptor.RTPWriter) interceptor.RTPWriter {
	var id uint8
	for _, ext := range info.RTPHeaderExtensions {
		if ext.URI == PlayoutDelayURI {
			id = uint8(ext.ID)
		}
	}
	if id == 0 {
		return writer
	}

	payload, err := playoutDelay.Marshal()
	if err != nil {
		return writer
	}

	return interceptor.RTPWriterFunc(func(header *rtp.Header, b []byte, attr interceptor.Attributes) (int, error) {
		// The header may share its Extensions array with other consumers of
		// the same packet: copy it before adding to it.
		h := *header
		h.Extensions = append([]rtp.Extension(nil), header.Extensions...)
		if err := h.SetExtension(id, payload); err != nil {
			return writer.Write(header, b, attr)
		}
		return writer.Write(&h, b, attr)
	})
}
