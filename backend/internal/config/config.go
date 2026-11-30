package config

import (
	"os"
	"strconv"
	"strings"
)

// Config is the process configuration, sourced from the environment.
type Config struct {
	Addr           string
	DataDir        string
	SocketPath     string
	SIPAddr        string
	MediaListen    string
	MediaAdvertise string
	ContactUser    string
	RTPMin         int
	RTPMax         int
	WebDir         string
	PiperBin       string
	PiperData      string
	TTSModelMan    string
	TTSModelWoman  string
	TTSCacheDir    string
	PublicBaseURL  string
	MasterKey      string
	SetupToken     string
	SecureCookies  bool
}

func env(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		switch strings.ToLower(v) {
		case "1", "true", "yes", "on":
			return true
		case "0", "false", "no", "off":
			return false
		}
	}
	return fallback
}

func Load() Config {
	return Config{
		Addr:           env("VANI_ADDR", ":8080"),
		DataDir:        env("VANI_DATA_DIR", "./data"),
		SocketPath:     env("JIO_SIP_SOCKET", "/run/jio-sip/control.sock"),
		SIPAddr:        env("VANI_SIP_ADDR", "127.0.0.1:5061"),
		MediaListen:    env("VANI_MEDIA_ADDR", "0.0.0.0:5070"),
		MediaAdvertise: env("VANI_MEDIA_ADVERTISE", "127.0.0.1"),
		ContactUser:    env("VANI_SIP_USER", "vani"),
		RTPMin:         envInt("VANI_RTP_MIN", 41000),
		RTPMax:         envInt("VANI_RTP_MAX", 41200),
		WebDir:         env("VANI_WEB_DIR", "./app/dist"),
		PiperBin:       env("VANI_PIPER_BIN", "/opt/piper/piper"),
		PiperData:      env("VANI_PIPER_DATA", "/opt/piper/espeak-ng-data"),
		TTSModelMan:    env("VANI_TTS_MODEL_MAN", "/opt/piper/models/en_US-ryan-low.onnx"),
		TTSModelWoman:  env("VANI_TTS_MODEL_WOMAN", "/opt/piper/models/en_US-lessac-low.onnx"),
		TTSCacheDir:    env("VANI_TTS_CACHE_DIR", ""),
		PublicBaseURL:  strings.TrimRight(env("VANI_PUBLIC_BASE_URL", ""), "/"),
		MasterKey:      env("VANI_MASTER_KEY", ""),
		SetupToken:     env("VANI_SETUP_TOKEN", ""),
		SecureCookies:  envBool("VANI_SECURE_COOKIES", false),
	}
}
