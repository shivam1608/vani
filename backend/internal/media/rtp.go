package media

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand"
	"net"
	"strings"
	"sync"
	"time"
)

const rtpFrameSamples = 160 // 20 ms at 8 kHz

type RTP struct {
	conn *net.UDPConn

	remoteMu    sync.RWMutex
	remote      *net.UDPAddr
	payloadType uint8
	dtmfType    uint8

	out  chan []byte
	stop chan struct{}
	once sync.Once

	writeMu sync.Mutex
	seq     uint16
	ts      uint32
	ssrc    uint32
	marker  bool

	onPayload func(payloadType uint8, payload []byte)
	onDTMF    func(digit string)

	lastDTMFMu sync.Mutex
	lastDTMF   int
}

func NewRTP(portMin, portMax int) (*RTP, error) {
	var conn *net.UDPConn
	var err error

	if portMin > 0 && portMax >= portMin {
		for port := portMin; port <= portMax; port++ {
			conn, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: port})
			if err == nil {
				break
			}
			conn = nil
		}
	}
	if conn == nil {
		conn, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	}
	if err != nil {
		return nil, fmt.Errorf("allocate RTP port: %w", err)
	}

	addr := conn.LocalAddr().(*net.UDPAddr)
	r := &RTP{
		conn:        conn,
		payloadType: payloadPCMU,
		out:         make(chan []byte, 100),
		stop:        make(chan struct{}),
		seq:         uint16(rand.Intn(65535)),
		ts:          rand.Uint32(),
		ssrc:        rand.Uint32(),
		marker:      true,
	}
	_ = addr
	return r, nil
}

func (r *RTP) LocalPort() int {
	if r == nil || r.conn == nil {
		return 0
	}
	return r.conn.LocalAddr().(*net.UDPAddr).Port
}

func (r *RTP) PayloadType() uint8 {
	r.remoteMu.RLock()
	defer r.remoteMu.RUnlock()
	return r.payloadType
}

func (r *RTP) SetRemote(ip string, port int, payloadType, dtmfType uint8) error {
	addr, err := net.ResolveUDPAddr("udp4", net.JoinHostPort(ip, fmt.Sprintf("%d", port)))
	if err != nil {
		return err
	}
	r.remoteMu.Lock()
	r.remote = addr
	r.payloadType = payloadType
	r.dtmfType = dtmfType
	r.remoteMu.Unlock()
	return nil
}

// learnRemote follows the actual RTP source. Softphones behind NAT often
// advertise a private address in SDP while sending media from a public or
// tailnet address. Switching to the observed source keeps the return path
// usable without requiring ICE.
func (r *RTP) learnRemote(src *net.UDPAddr) {
	if src == nil || src.IP == nil || src.IP.IsUnspecified() || src.Port <= 0 {
		return
	}
	r.remoteMu.Lock()
	defer r.remoteMu.Unlock()
	if r.remote == nil {
		r.remote = &net.UDPAddr{IP: append(net.IP(nil), src.IP...), Port: src.Port, Zone: src.Zone}
		return
	}
	if r.remote.IP.Equal(src.IP) {
		if r.remote.Port != src.Port {
			r.remote.Port = src.Port
		}
		return
	}
	if r.remote.IP.IsPrivate() || r.remote.IP.IsLoopback() || r.remote.IP.IsUnspecified() {
		r.remote = &net.UDPAddr{IP: append(net.IP(nil), src.IP...), Port: src.Port, Zone: src.Zone}
	}
}

func (r *RTP) SetCallbacks(onPayload func(uint8, []byte), onDTMF func(string)) {
	r.onPayload = onPayload
	r.onDTMF = onDTMF
}

func (r *RTP) Start() {
	go r.readLoop()
	go r.writeLoop()
}

func (r *RTP) Close() {
	r.once.Do(func() {
		close(r.stop)
		if r.conn != nil {
			_ = r.conn.Close()
		}
	})
}

func (r *RTP) readLoop() {
	buf := make([]byte, 2048)
	for {
		n, src, err := r.conn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-r.stop:
				return
			default:
			}
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		if n < 12 {
			continue
		}
		if buf[0]>>6 != 2 {
			continue // RTCP or garbage
		}
		pt := buf[1] & 0x7f
		if pt >= 200 && pt <= 204 {
			continue
		}

		cc := int(buf[0] & 0x0f)
		offset := 12 + cc*4
		if buf[0]&0x10 != 0 {
			if n < offset+4 {
				continue
			}
			extLen := int(binary.BigEndian.Uint16(buf[offset+2 : offset+4]))
			offset += 4 + extLen*4
		}
		if offset > n {
			continue
		}
		payload := buf[offset:n]
		r.learnRemote(src)

		r.remoteMu.RLock()
		dtmfType := r.dtmfType
		r.remoteMu.RUnlock()

		if dtmfType != 0 && pt == dtmfType && len(payload) >= 4 {
			r.handleDTMF(payload)
			continue
		}
		if r.onPayload != nil && len(payload) > 0 {
			cp := make([]byte, len(payload))
			copy(cp, payload)
			r.onPayload(pt, cp)
		}
	}
}

func (r *RTP) handleDTMF(payload []byte) {
	event := int(payload[0])
	ended := payload[1]&0x80 != 0

	r.lastDTMFMu.Lock()
	previous := r.lastDTMF
	if !ended && previous != event {
		r.lastDTMF = event
	}
	if ended && previous == event {
		r.lastDTMF = -1
	}
	r.lastDTMFMu.Unlock()

	if ended || previous == event {
		return
	}
	if r.onDTMF != nil {
		if digit, ok := dtmfDigit(event); ok {
			r.onDTMF(digit)
		}
	}
}

func dtmfDigit(event int) (string, bool) {
	switch {
	case event >= 0 && event <= 9:
		return string(rune('0' + event)), true
	case event == 10:
		return "*", true
	case event == 11:
		return "#", true
	case event >= 12 && event <= 15:
		return string(rune('A' + event - 12)), true
	}
	return "", false
}

func dtmfEvent(digit byte) (byte, bool) {
	switch {
	case digit >= '0' && digit <= '9':
		return digit - '0', true
	case digit == '*':
		return 10, true
	case digit == '#':
		return 11, true
	case digit >= 'A' && digit <= 'D':
		return digit - 'A' + 12, true
	case digit >= 'a' && digit <= 'd':
		return digit - 'a' + 12, true
	}
	return 0, false
}

func (r *RTP) writeLoop() {
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-r.stop:
			return
		case <-ticker.C:
			frame := silenceFrame(r.payloadType)
			select {
			case f := <-r.out:
				if len(f) > 0 {
					frame = f
				}
			default:
			}
			r.send(frame, r.marker)
			r.marker = false
		}
	}
}

func (r *RTP) send(payload []byte, marker bool) {
	r.remoteMu.RLock()
	remote := r.remote
	pt := r.payloadType
	r.remoteMu.RUnlock()
	if remote == nil || len(payload) == 0 {
		return
	}

	r.writeMu.Lock()
	defer r.writeMu.Unlock()

	packet := make([]byte, 12+len(payload))
	packet[0] = 0x80
	packet[1] = pt & 0x7f
	if marker {
		packet[1] |= 0x80
	}
	binary.BigEndian.PutUint16(packet[2:4], r.seq)
	binary.BigEndian.PutUint32(packet[4:8], r.ts)
	binary.BigEndian.PutUint32(packet[8:12], r.ssrc)
	copy(packet[12:], payload)

	_, _ = r.conn.WriteToUDP(packet, remote)
	r.seq++
	r.ts += rtpFrameSamples
}

// SendAudio queues mu-law audio. Frames are split into 20 ms chunks.
func (r *RTP) SendAudio(payload []byte) {
	for len(payload) > 0 {
		n := len(payload)
		if n > rtpFrameSamples {
			n = rtpFrameSamples
		}
		chunk := make([]byte, n)
		copy(chunk, payload[:n])
		payload = payload[n:]

		select {
		case <-r.stop:
			return
		default:
		}
		select {
		case r.out <- chunk:
		default:
			// Drop the oldest frame rather than growing latency.
			select {
			case <-r.out:
			default:
			}
			select {
			case r.out <- chunk:
			default:
			}
		}
	}
}

func (r *RTP) SendSilence(milliseconds int) {
	frames := milliseconds / 20
	silence := silenceFrame(r.payloadType)
	for i := 0; i < frames; i++ {
		select {
		case <-r.stop:
			return
		case r.out <- append([]byte(nil), silence...):
		default:
			return
		}
	}
}

func (r *RTP) ClearOutbound() {
	for {
		select {
		case <-r.out:
		default:
			return
		}
	}
}

// SendDTMF sends RFC 4733 digits.
func (r *RTP) SendDTMF(digits string) {
	for i := 0; i < len(digits); i++ {
		event, ok := dtmfEvent(digits[i])
		if !ok {
			continue
		}
		r.sendDTMFEvent(event)
		time.Sleep(120 * time.Millisecond)
	}
}

func (r *RTP) sendDTMFEvent(event byte) {
	r.remoteMu.RLock()
	remote := r.remote
	dtmfType := r.dtmfType
	r.remoteMu.RUnlock()
	if remote == nil || dtmfType == 0 {
		return
	}

	send := func(payload []byte, marker bool) {
		r.writeMu.Lock()
		defer r.writeMu.Unlock()
		packet := make([]byte, 12+len(payload))
		packet[0] = 0x80
		packet[1] = dtmfType & 0x7f
		if marker {
			packet[1] |= 0x80
		}
		binary.BigEndian.PutUint16(packet[2:4], r.seq)
		binary.BigEndian.PutUint32(packet[4:8], r.ts)
		binary.BigEndian.PutUint32(packet[8:12], r.ssrc)
		copy(packet[12:], payload)
		_, _ = r.conn.WriteToUDP(packet, remote)
		r.seq++
		r.ts += rtpFrameSamples
	}

	duration := uint16(160)
	for i := 0; i < 3; i++ {
		payload := []byte{event, 10, byte(duration >> 8), byte(duration)}
		send(payload, i == 0)
		duration += 160
		time.Sleep(20 * time.Millisecond)
	}
	end := []byte{event, 0x80 | 10, byte(duration >> 8), byte(duration)}
	send(end, false)
}

func (r *RTP) RemoteString() string {
	r.remoteMu.RLock()
	defer r.remoteMu.RUnlock()
	if r.remote == nil {
		return ""
	}
	return r.remote.String()
}

var _ = strings.TrimSpace
