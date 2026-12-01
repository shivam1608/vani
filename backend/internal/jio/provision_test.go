package jio

import (
	"testing"
)

// The Jio ONT returns an X-Amn header with a bare CR. net/http refuses the
// response, but the raw parser must still read the status, cookie and body.
func TestParseRouterResponseWithMalformedHeader(t *testing.T) {
	raw := []byte("HTTP/1.1 200 OK\r\n" +
		"Content-Length: 2\r\n" +
		"X-Amn:  +91********90\r\n" +
		"Set-Cookie: jio=abc; Path=/; HttpOnly\r\n" +
		"\r\nok")

	end := findHeaderEnd(raw)
	if end < 0 {
		t.Fatal("header end not found")
	}
	header := raw[:end]
	body := raw[end:]

	if got := parseStatus(header); got != 200 {
		t.Fatalf("status = %d", got)
	}
	if got := parseContentLength(header); got != 2 {
		t.Fatalf("content-length = %d", got)
	}
	client := newRouterClient("127.0.0.1")
	client.parseCookies(header)
	if client.cookies["jio"] != "abc" {
		t.Fatalf("cookie = %q", client.cookies["jio"])
	}
	if string(body) != "ok" {
		t.Fatalf("body = %q", body)
	}
}

func TestParseRouterResponseWithLeadingNoise(t *testing.T) {
	raw := []byte("\r\n\r\nHTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")
	raw = trimResponsePrefix(raw)
	end := findHeaderEnd(raw)
	if end < 0 {
		t.Fatal("header end not found")
	}
	if got := parseStatus(raw[:end]); got != 200 {
		t.Fatalf("status = %d", got)
	}
	if body := raw[end:]; string(body) != "ok" {
		t.Fatalf("body = %q", body)
	}
}

func TestParseRouterResponseWithBareCR(t *testing.T) {
	raw := []byte("HTTP/1.1 200 OK\r\n" +
		"X-Amn:  +91********90\r" +
		"Set-Cookie: jio=xyz; Path=/\r\n" +
		"\r\nok")

	end := findHeaderEnd(raw)
	if end < 0 {
		t.Fatal("header end not found")
	}
	header := raw[:end]
	if got := parseStatus(header); got != 200 {
		t.Fatalf("status = %d", got)
	}
	client := newRouterClient("127.0.0.1")
	client.parseCookies(header)
	if client.cookies["jio"] != "xyz" {
		t.Fatalf("cookie = %q", client.cookies["jio"])
	}
	if body := raw[end:]; string(body) != "ok" {
		t.Fatalf("body = %q", body)
	}
}
