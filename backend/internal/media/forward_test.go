package media

import "testing"

func TestParseForwardURI(t *testing.T) {
	cases := []struct {
		uri  string
		user string
		host string
		port int
	}{
		{"sip:1001@192.168.29.20:5060", "1001", "192.168.29.20", 5060},
		{"sip:1001@192.168.29.20", "1001", "192.168.29.20", 5060},
		{"sip:192.168.29.20:5070", "", "192.168.29.20", 5070},
		{"<sip:1001@pbx.example.test;transport=udp>", "1001", "pbx.example.test", 5060},
	}
	for _, tc := range cases {
		got, err := parseForwardURI(tc.uri)
		if err != nil {
			t.Fatalf("parseForwardURI(%q): %v", tc.uri, err)
		}
		if got.user != tc.user || got.host != tc.host || got.port != tc.port {
			t.Errorf("parseForwardURI(%q) = %#v, want user=%q host=%q port=%d", tc.uri, got, tc.user, tc.host, tc.port)
		}
	}

	for _, bad := range []string{"https://example.test", "sips:1001@host", "sip:", "sip:user@host:bad"} {
		if _, err := parseForwardURI(bad); err == nil {
			t.Errorf("parseForwardURI(%q) did not fail", bad)
		}
	}
}

func TestForwardUser(t *testing.T) {
	cases := map[string]string{
		"+919876543210":            "+919876543210",
		"sip:+919876543210@host":   "+919876543210",
		"<sip:+919876543210@host>": "+919876543210",
		"":                         "",
	}
	for input, want := range cases {
		if got := forwardUser(input); got != want {
			t.Errorf("forwardUser(%q) = %q, want %q", input, got, want)
		}
	}
}
