package media

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/pion/sdp/v3"
)

type SDPInfo struct {
	RemoteIP    string
	RemotePort  int
	PayloadType uint8
	Codec       string
	DTMFType    uint8
}

func buildSDP(localIP string, port int, formats []string, attrs []sdp.Attribute) []byte {
	desc := &sdp.SessionDescription{
		Version:     sdp.Version(0),
		Origin:      sdp.Origin{Username: "-", SessionID: uint64(time.Now().UnixNano()), SessionVersion: 1, NetworkType: "IN", AddressType: "IP4", UnicastAddress: localIP},
		SessionName: sdp.SessionName("Vani"),
		ConnectionInformation: &sdp.ConnectionInformation{
			NetworkType: "IN", AddressType: "IP4", Address: &sdp.Address{Address: localIP},
		},
		TimeDescriptions: []sdp.TimeDescription{{Timing: sdp.Timing{StartTime: 0, StopTime: 0}}},
		MediaDescriptions: []*sdp.MediaDescription{{
			MediaName: sdp.MediaName{
				Media:   "audio",
				Port:    sdp.RangedPort{Value: port},
				Protos:  []string{"RTP/AVP"},
				Formats: formats,
			},
			Attributes: attrs,
		}},
	}
	body, _ := desc.Marshal()
	return body
}

func buildOffer(localIP string, port int) []byte {
	return buildSDP(localIP, port, []string{"0", "8", "101"}, []sdp.Attribute{
		{Key: "rtpmap", Value: "0 PCMU/8000"},
		{Key: "rtpmap", Value: "8 PCMA/8000"},
		{Key: "rtpmap", Value: "101 telephone-event/8000"},
		{Key: "fmtp", Value: "101 0-16"},
		{Key: "ptime", Value: "20"},
		{Key: "sendrecv", Value: ""},
	})
}

// buildAnswer picks PCMU when offered, otherwise PCMA, and mirrors the
// telephone-event payload type when the offer includes it.
func buildAnswer(localIP string, port int, offer []byte) ([]byte, SDPInfo, error) {
	desc, media, remoteIP, remotePort, err := parseRemoteSDP(offer)
	if err != nil {
		return nil, SDPInfo{}, err
	}
	_ = desc

	formats := map[uint8]string{}
	var dtmf uint8
	for _, f := range media.MediaName.Formats {
		pt64, err := strconv.ParseUint(f, 10, 8)
		if err != nil {
			continue
		}
		pt := uint8(pt64)
		switch pt {
		case payloadPCMU:
			formats[pt] = "PCMU"
		case payloadPCMA:
			formats[pt] = "PCMA"
		}
		if codec, ok := codecForPT(media, pt); ok && strings.HasPrefix(codec, "telephone-event") {
			dtmf = pt
		}
	}

	chosen := uint8(255)
	codec := ""
	if _, ok := formats[payloadPCMU]; ok {
		chosen, codec = payloadPCMU, "PCMU"
	} else if _, ok := formats[payloadPCMA]; ok {
		chosen, codec = payloadPCMA, "PCMA"
	}
	if chosen == 255 {
		return nil, SDPInfo{}, errors.New("no supported codec in SDP offer")
	}

	list := []string{strconv.Itoa(int(chosen))}
	attrs := []sdp.Attribute{
		{Key: "rtpmap", Value: fmt.Sprintf("%d %s/8000", chosen, codec)},
		{Key: "ptime", Value: "20"},
		{Key: "sendrecv", Value: ""},
	}
	if dtmf != 0 {
		list = append(list, strconv.Itoa(int(dtmf)))
		attrs = append(attrs, sdp.Attribute{Key: "rtpmap", Value: fmt.Sprintf("%d telephone-event/8000", dtmf)})
		attrs = append(attrs, sdp.Attribute{Key: "fmtp", Value: fmt.Sprintf("%d 0-16", dtmf)})
	}

	return buildSDP(localIP, port, list, attrs), SDPInfo{
		RemoteIP:    remoteIP,
		RemotePort:  remotePort,
		PayloadType: chosen,
		Codec:       codec,
		DTMFType:    dtmf,
	}, nil
}

func parseAnswer(body []byte) (SDPInfo, error) {
	_, media, remoteIP, remotePort, err := parseRemoteSDP(body)
	if err != nil {
		return SDPInfo{}, err
	}
	chosen := uint8(255)
	codec := ""
	for _, f := range media.MediaName.Formats {
		pt64, err := strconv.ParseUint(f, 10, 8)
		if err != nil {
			continue
		}
		pt := uint8(pt64)
		if pt == payloadPCMU || pt == payloadPCMA {
			chosen = pt
			if pt == payloadPCMU {
				codec = "PCMU"
			} else {
				codec = "PCMA"
			}
			break
		}
	}
	if chosen == 255 {
		return SDPInfo{}, errors.New("no supported codec in SDP answer")
	}
	var dtmf uint8
	for _, f := range media.MediaName.Formats {
		pt64, err := strconv.ParseUint(f, 10, 8)
		if err != nil {
			continue
		}
		pt := uint8(pt64)
		if c, ok := codecForPT(media, pt); ok && strings.HasPrefix(c, "telephone-event") {
			dtmf = pt
		}
	}
	return SDPInfo{RemoteIP: remoteIP, RemotePort: remotePort, PayloadType: chosen, Codec: codec, DTMFType: dtmf}, nil
}

func parseRemoteSDP(body []byte) (*sdp.SessionDescription, *sdp.MediaDescription, string, int, error) {
	if len(body) == 0 {
		return nil, nil, "", 0, errors.New("empty SDP")
	}
	var desc sdp.SessionDescription
	if err := desc.Unmarshal(body); err != nil {
		return nil, nil, "", 0, fmt.Errorf("parse SDP: %w", err)
	}
	if len(desc.MediaDescriptions) == 0 {
		return nil, nil, "", 0, errors.New("SDP has no media")
	}
	media := desc.MediaDescriptions[0]
	remoteIP := ""
	if desc.ConnectionInformation != nil && desc.ConnectionInformation.Address != nil {
		remoteIP = desc.ConnectionInformation.Address.Address
	}
	if media.ConnectionInformation != nil && media.ConnectionInformation.Address != nil {
		remoteIP = media.ConnectionInformation.Address.Address
	}
	if remoteIP == "" {
		return nil, nil, "", 0, errors.New("SDP has no connection address")
	}
	if desc.Origin.AddressType == "IP6" || strings.Contains(remoteIP, ":") {
		return nil, nil, "", 0, errors.New("IPv6 RTP is not supported")
	}
	return &desc, media, remoteIP, media.MediaName.Port.Value, nil
}

func codecForPT(media *sdp.MediaDescription, pt uint8) (string, bool) {
	prefix := strconv.Itoa(int(pt)) + " "
	for _, attr := range media.Attributes {
		if attr.Key == "rtpmap" && strings.HasPrefix(attr.Value, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(attr.Value, prefix)), true
		}
	}
	switch pt {
	case payloadPCMU:
		return "PCMU/8000", true
	case payloadPCMA:
		return "PCMA/8000", true
	}
	return "", false
}
