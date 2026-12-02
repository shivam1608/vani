package media

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

type StreamConfig struct {
	URL          string
	Name         string
	CustomParams map[string]string
	SendOnly     bool
}

type mediaStream struct {
	ws        *websocket.Conn
	call      *Call
	sid       string
	cfg       StreamConfig
	seq       int64
	ts        int64
	writeMu   sync.Mutex
	closeOnce sync.Once
	done      chan struct{}
}

func newMediaStream(ctx context.Context, cfg StreamConfig, call *Call) (*mediaStream, error) {
	if cfg.URL == "" {
		return nil, errors.New("stream URL is empty")
	}
	dialer := websocket.Dialer{
		HandshakeTimeout: 10 * time.Second,
		Proxy:            http.ProxyFromEnvironment,
	}
	conn, resp, err := dialer.DialContext(ctx, cfg.URL, nil)
	if err != nil {
		if resp != nil {
			return nil, errors.New("stream dial failed: " + resp.Status)
		}
		return nil, err
	}
	conn.SetReadLimit(1 << 20)

	s := &mediaStream{
		ws:   conn,
		call: call,
		sid:  "MZ" + randomHex(16),
		cfg:  cfg,
		done: make(chan struct{}),
	}
	if err := s.sendHandshake(); err != nil {
		conn.Close()
		return nil, err
	}
	go s.readLoop()
	return s, nil
}

func (s *mediaStream) sendHandshake() error {
	if err := s.writeJSON(map[string]any{
		"event":    "connected",
		"protocol": "Call",
		"version":  "1.0.0",
	}); err != nil {
		return err
	}
	params := s.cfg.CustomParams
	if params == nil {
		params = map[string]string{}
	}
	return s.writeJSON(map[string]any{
		"event":          "start",
		"sequenceNumber": "1",
		"streamSid":      s.sid,
		"start": map[string]any{
			"streamSid":  s.sid,
			"accountSid": s.call.AccountSID,
			"callSid":    s.call.SID,
			"tracks":     []string{"inbound"},
			"mediaFormat": map[string]any{
				"encoding":   "audio/x-mulaw",
				"sampleRate": 8000,
				"channels":   1,
			},
			"customParameters": params,
		},
	})
}

func (s *mediaStream) SendAudio(muLaw []byte) {
	if len(muLaw) == 0 {
		return
	}
	s.writeMu.Lock()
	s.seq++
	seq := s.seq + 1
	s.ts += 20
	ts := s.ts
	s.writeMu.Unlock()

	_ = s.writeJSON(map[string]any{
		"event":          "media",
		"sequenceNumber": intToStr(seq),
		"streamSid":      s.sid,
		"media": map[string]any{
			"track":     "inbound",
			"chunk":     intToStr(seq),
			"timestamp": intToStr(ts),
			"payload":   base64.StdEncoding.EncodeToString(muLaw),
		},
	})
}

func (s *mediaStream) readLoop() {
	defer s.Close()
	for {
		_, data, err := s.ws.ReadMessage()
		if err != nil {
			s.call.streamClosed(s)
			return
		}
		var envelope struct {
			Event     string          `json:"event"`
			StreamSid string          `json:"streamSid"`
			Media     json.RawMessage `json:"media"`
			Mark      json.RawMessage `json:"mark"`
			DTMF      json.RawMessage `json:"dtmf"`
		}
		if err := json.Unmarshal(data, &envelope); err != nil {
			continue
		}
		switch envelope.Event {
		case "media":
			if s.cfg.SendOnly {
				continue
			}
			var media struct {
				Payload string `json:"payload"`
			}
			if err := json.Unmarshal(envelope.Media, &media); err != nil {
				continue
			}
			payload, err := base64.StdEncoding.DecodeString(media.Payload)
			if err != nil {
				continue
			}
			s.call.audioFromStream(payload)
		case "clear":
			s.call.clearOutbound()
		case "dtmf":
			if !s.cfg.SendOnly {
				var dtmf struct {
					Digit string `json:"digit"`
				}
				if json.Unmarshal(envelope.DTMF, &dtmf) == nil && dtmf.Digit != "" {
					s.call.sendDTMF(dtmf.Digit)
				}
			}
		case "stop":
			return
		}
	}
}

func (s *mediaStream) Close() {
	s.closeOnce.Do(func() {
		_ = s.writeJSON(map[string]any{
			"event":     "stop",
			"streamSid": s.sid,
		})
		_ = s.ws.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""),
			time.Now().Add(time.Second))
		_ = s.ws.Close()
		close(s.done)
	})
}

func (s *mediaStream) writeJSON(v any) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_ = s.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return s.ws.WriteJSON(v)
}

func intToStr(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [24]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

var _ = slog.Info
