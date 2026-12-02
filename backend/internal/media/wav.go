package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const maxWAVBytes = 32 << 20

type wavInfo struct {
	SampleRate int
	Channels   int
	Bits       int
	Format     int
	Data       []byte
}

func parseWAV(raw []byte) (*wavInfo, error) {
	if len(raw) < 12 || string(raw[0:4]) != "RIFF" || string(raw[8:12]) != "WAVE" {
		return nil, errors.New("not a WAV file")
	}
	info := &wavInfo{}
	offset := 12
	for offset+8 <= len(raw) {
		id := string(raw[offset : offset+4])
		size := int(binary.LittleEndian.Uint32(raw[offset+4 : offset+8]))
		offset += 8
		if size < 0 || offset+size > len(raw) {
			break
		}
		chunk := raw[offset : offset+size]
		switch id {
		case "fmt ":
			if len(chunk) < 16 {
				return nil, errors.New("invalid WAV fmt chunk")
			}
			info.Format = int(binary.LittleEndian.Uint16(chunk[0:2]))
			info.Channels = int(binary.LittleEndian.Uint16(chunk[2:4]))
			info.SampleRate = int(binary.LittleEndian.Uint32(chunk[4:8]))
			info.Bits = int(binary.LittleEndian.Uint16(chunk[14:16]))
		case "data":
			info.Data = chunk
		}
		offset += size
		if size%2 == 1 {
			offset++
		}
	}
	if info.SampleRate <= 0 || info.Channels <= 0 || len(info.Data) == 0 {
		return nil, errors.New("WAV file has no audio data")
	}
	return info, nil
}

func wavToMuLaw(info *wavInfo) ([]byte, error) {
	switch info.Format {
	case 7: // mu-law
		if info.SampleRate == 8000 && info.Channels == 1 {
			return append([]byte(nil), info.Data...), nil
		}
		pcm := make([]int16, len(info.Data))
		for i, b := range info.Data {
			pcm[i] = muLawToLinear(b)
		}
		pcm = mixToMono8k(pcm, info.SampleRate, info.Channels)
		out := make([]byte, len(pcm))
		for i, s := range pcm {
			out[i] = linearToMuLaw(s)
		}
		return out, nil

	case 6: // A-law
		pcm := make([]int16, len(info.Data))
		for i, b := range info.Data {
			pcm[i] = aLawToLinear(b)
		}
		pcm = mixToMono8k(pcm, info.SampleRate, info.Channels)
		out := make([]byte, len(pcm))
		for i, s := range pcm {
			out[i] = linearToMuLaw(s)
		}
		return out, nil

	case 1: // PCM
		var pcm []int16
		switch info.Bits {
		case 16:
			pcm = make([]int16, len(info.Data)/2)
			for i := range pcm {
				pcm[i] = int16(binary.LittleEndian.Uint16(info.Data[i*2:]))
			}
		case 8:
			pcm = make([]int16, len(info.Data))
			for i, b := range info.Data {
				pcm[i] = int16(int(b)-128) << 8
			}
		default:
			return nil, fmt.Errorf("unsupported WAV bit depth %d", info.Bits)
		}
		pcm = mixToMono8k(pcm, info.SampleRate, info.Channels)
		out := make([]byte, len(pcm))
		for i, s := range pcm {
			out[i] = linearToMuLaw(s)
		}
		return out, nil
	}
	return nil, fmt.Errorf("unsupported WAV format %d", info.Format)
}

func mixToMono8k(pcm []int16, sampleRate, channels int) []int16 {
	if channels > 1 {
		frames := len(pcm) / channels
		mono := make([]int16, frames)
		for i := 0; i < frames; i++ {
			sum := 0
			for c := 0; c < channels; c++ {
				sum += int(pcm[i*channels+c])
			}
			mono[i] = int16(sum / channels)
		}
		pcm = mono
	}
	if sampleRate == 8000 || sampleRate <= 0 {
		return pcm
	}
	ratio := float64(sampleRate) / 8000.0
	outLen := int(float64(len(pcm)) / ratio)
	out := make([]int16, outLen)
	for i := 0; i < outLen; i++ {
		pos := float64(i) * ratio
		idx := int(pos)
		frac := pos - float64(idx)
		a := pcm[idx]
		b := a
		if idx+1 < len(pcm) {
			b = pcm[idx+1]
		}
		out[i] = int16(float64(a) + (float64(b)-float64(a))*frac)
	}
	return out
}

func loadWAV(ctx context.Context, client *http.Client, source string) ([]byte, error) {
	if strings.HasPrefix(source, "http://") || strings.HasPrefix(source, "https://") {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
		if err != nil {
			return nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("play URL returned HTTP %d", resp.StatusCode)
		}
		return io.ReadAll(io.LimitReader(resp.Body, maxWAVBytes))
	}
	path := strings.TrimPrefix(source, "file://")
	return os.ReadFile(path)
}

type Recorder struct {
	mu   sync.Mutex
	file *os.File
	path string
	n    int64
}

// NewRecorder writes an 8 kHz mono mu-law WAV. It is opened with a placeholder
// header that is patched on Close.
func NewRecorder(path string) (*Recorder, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	r := &Recorder{file: f, path: path}
	if err := r.writeHeader(0); err != nil {
		f.Close()
		return nil, err
	}
	return r, nil
}

func (r *Recorder) writeHeader(dataLen int64) error {
	header := make([]byte, 44)
	copy(header[0:4], "RIFF")
	binary.LittleEndian.PutUint32(header[4:8], uint32(36+dataLen))
	copy(header[8:12], "WAVE")
	copy(header[12:16], "fmt ")
	binary.LittleEndian.PutUint32(header[16:20], 16)
	binary.LittleEndian.PutUint16(header[20:22], 7) // WAVE_FORMAT_MULAW
	binary.LittleEndian.PutUint16(header[22:24], 1)
	binary.LittleEndian.PutUint32(header[24:28], 8000)
	binary.LittleEndian.PutUint32(header[28:32], 8000)
	binary.LittleEndian.PutUint16(header[32:34], 1)
	binary.LittleEndian.PutUint16(header[34:36], 8)
	copy(header[36:40], "data")
	binary.LittleEndian.PutUint32(header[40:44], uint32(dataLen))
	_, err := r.file.WriteAt(header, 0)
	return err
}

func (r *Recorder) WriteMuLaw(payload []byte) {
	if r == nil || len(payload) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file == nil {
		return
	}
	n, err := r.file.Write(payload)
	if err == nil {
		r.n += int64(n)
	}
}

func (r *Recorder) Close() (string, int, error) {
	if r == nil {
		return "", 0, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file == nil {
		return r.path, 0, nil
	}
	err := r.writeHeader(r.n)
	if closeErr := r.file.Close(); err == nil {
		err = closeErr
	}
	r.file = nil
	duration := int(r.n / 8000)
	return r.path, duration, err
}

func wavBytesToFrames(data []byte) [][]byte {
	var frames [][]byte
	for len(data) > 0 {
		n := len(data)
		if n > rtpFrameSamples {
			n = rtpFrameSamples
		}
		frames = append(frames, append([]byte(nil), data[:n]...))
		data = data[n:]
	}
	return frames
}

var _ = bytes.MinRead
