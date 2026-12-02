package media

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

type ttsOptions struct {
	PiperBin   string
	PiperData  string
	ModelMan   string
	ModelWoman string
	CacheDir   string
}

type ttsEngine struct {
	piperBin   string
	piperData  string
	modelMan   string
	modelWoman string
	cacheDir   string
	mu         sync.Mutex
}

func newTTSEngine(options ttsOptions) *ttsEngine {
	if strings.TrimSpace(options.PiperBin) == "" {
		options.PiperBin = "/opt/piper/piper"
	}
	if strings.TrimSpace(options.PiperData) == "" {
		options.PiperData = "/opt/piper/espeak-ng-data"
	}
	if strings.TrimSpace(options.ModelMan) == "" {
		options.ModelMan = "/opt/piper/models/en_US-ryan-low.onnx"
	}
	if strings.TrimSpace(options.ModelWoman) == "" {
		options.ModelWoman = "/opt/piper/models/en_US-lessac-low.onnx"
	}
	if strings.TrimSpace(options.CacheDir) == "" {
		options.CacheDir = filepath.Join(os.TempDir(), "vani-tts-cache")
	}
	_ = os.MkdirAll(options.CacheDir, 0o700)
	return &ttsEngine{
		piperBin:   options.PiperBin,
		piperData:  options.PiperData,
		modelMan:   options.ModelMan,
		modelWoman: options.ModelWoman,
		cacheDir:   options.CacheDir,
	}
}

func (t *ttsEngine) synthesize(ctx context.Context, text, language, voice string) ([]byte, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil
	}
	if len([]rune(text)) > 2000 {
		text = string([]rune(text)[:2000])
	}

	// Serialize synthesis so a call cannot start multiple ONNX inferences at
	// once. Cache hits are cheap and return immediately.
	t.mu.Lock()
	defer t.mu.Unlock()

	model, err := t.piperModel(language, voice)
	if err != nil {
		return nil, err
	}
	key := cacheKey(model, text)
	if audio, ok := t.readCache(key); ok {
		return audio, nil
	}
	audio, err := t.synthesizePiper(ctx, model, text)
	if err != nil {
		return nil, err
	}
	t.writeCache(key, audio)
	return audio, nil
}

func (t *ttsEngine) piperModel(language, voice string) (string, error) {
	lang := strings.ToLower(strings.TrimSpace(language))
	if lang != "" && !strings.HasPrefix(lang, "en") {
		return "", fmt.Errorf("TTS currently supports English only (got %q)", language)
	}
	model := t.modelMan
	if ttsGender(voice) == "woman" {
		model = t.modelWoman
	}
	if model == "" {
		return "", errors.New("TTS voice model is not configured")
	}
	if _, err := os.Stat(model); err != nil {
		return "", fmt.Errorf("TTS voice model is missing: %w", err)
	}
	if _, err := os.Stat(t.piperBin); err != nil {
		return "", fmt.Errorf("TTS binary is missing: %w", err)
	}
	return model, nil
}

func (t *ttsEngine) synthesizePiper(ctx context.Context, model, text string) ([]byte, error) {
	file, err := os.CreateTemp("", "vani-piper-*.wav")
	if err != nil {
		return nil, err
	}
	path := file.Name()
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return nil, err
	}
	defer os.Remove(path)

	args := []string{
		"--model", model,
		"--output_file", path,
		"--sentence_silence", "0.15",
		"--quiet",
	}
	if t.piperData != "" {
		args = append(args, "--espeak_data", t.piperData)
	}
	cmd := exec.CommandContext(ctx, t.piperBin, args...)
	cmd.Stdin = strings.NewReader(text)
	libPath := filepath.Dir(t.piperBin)
	if existing := os.Getenv("LD_LIBRARY_PATH"); existing != "" {
		libPath += ":" + existing
	}
	cmd.Env = append(os.Environ(), "LD_LIBRARY_PATH="+libPath)
	output, err := cmd.CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(output))
		if message == "" {
			message = err.Error()
		}
		return nil, fmt.Errorf("piper: %s", message)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	info, err := parseWAV(raw)
	if err != nil {
		return nil, err
	}
	audio, err := wavToMuLaw(info)
	if err != nil {
		return nil, err
	}
	if len(audio) == 0 {
		return nil, errors.New("piper produced no audio")
	}
	return audio, nil
}

func (t *ttsEngine) readCache(key string) ([]byte, bool) {
	audio, err := os.ReadFile(filepath.Join(t.cacheDir, key+".ulaw"))
	if err != nil || len(audio) == 0 {
		return nil, false
	}
	return audio, true
}

func (t *ttsEngine) writeCache(key string, audio []byte) {
	if len(audio) == 0 {
		return
	}
	tmp, err := os.CreateTemp(t.cacheDir, "*.tmp")
	if err != nil {
		return
	}
	path := tmp.Name()
	if _, err := tmp.Write(audio); err != nil {
		tmp.Close()
		_ = os.Remove(path)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(path)
		return
	}
	_ = os.Rename(path, filepath.Join(t.cacheDir, key+".ulaw"))
}

func cacheKey(parts ...string) string {
	hash := sha256.New()
	for _, part := range parts {
		_, _ = hash.Write([]byte(part))
		_, _ = hash.Write([]byte{0})
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func ttsGender(voice string) string {
	v := strings.ToLower(strings.TrimSpace(voice))
	switch {
	case v == "woman", v == "female":
		return "woman"
	case v == "man", v == "male":
		return "man"
	}
	femaleNames := []string{
		"joanna", "salli", "amy", "emma", "olivia", "aria", "jenny", "michelle",
		"nicole", "vicki", "kendra", "kimberly", "ivy", "raveena", "ines",
		"lessac", "kathleen", "ljspeech",
	}
	for _, name := range femaleNames {
		if strings.Contains(v, name) {
			return "woman"
		}
	}
	return "man"
}
