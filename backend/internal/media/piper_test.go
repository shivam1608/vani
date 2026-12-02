package media

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestPiperSay(t *testing.T) {
	bin := os.Getenv("VANI_TEST_PIPER_BIN")
	if bin == "" {
		bin = "/opt/piper/piper"
	}
	data := os.Getenv("VANI_TEST_PIPER_DATA")
	if data == "" {
		data = "/opt/piper/espeak-ng-data"
	}
	man := os.Getenv("VANI_TEST_PIPER_MAN")
	if man == "" {
		man = "/opt/piper/models/en_US-ryan-low.onnx"
	}
	woman := os.Getenv("VANI_TEST_PIPER_WOMAN")
	if woman == "" {
		woman = "/opt/piper/models/en_US-lessac-low.onnx"
	}
	for _, path := range []string{bin, data, man, woman} {
		if _, err := os.Stat(path); err != nil {
			t.Skipf("Piper asset not available: %s", path)
		}
	}

	cacheDir := t.TempDir()
	tts := newTTSEngine(ttsOptions{
		PiperBin:   bin,
		PiperData:  data,
		ModelMan:   man,
		ModelWoman: woman,
		CacheDir:   cacheDir,
	})
	for _, voice := range []string{"man", "woman"} {
		audio, err := tts.synthesize(context.Background(), "Press one for sales.", "en-US", voice)
		if err != nil {
			t.Fatalf("%s: %v", voice, err)
		}
		if len(audio) < 8000 {
			t.Fatalf("%s: only %d bytes of audio", voice, len(audio))
		}
	}

	files, err := filepath.Glob(filepath.Join(cacheDir, "*.ulaw"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("cache has %d files, want 2", len(files))
	}

	// The second synthesis should come from cache and produce the same bytes.
	first, err := tts.synthesize(context.Background(), "Press one for sales.", "en-US", "woman")
	if err != nil {
		t.Fatal(err)
	}
	second, err := tts.synthesize(context.Background(), "Press one for sales.", "en-US", "woman")
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Fatal("cached audio changed between calls")
	}
}
