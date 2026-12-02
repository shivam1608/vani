package media

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestParseTwiMLOrderedVerbs(t *testing.T) {
	body := `<Response>
		<Say language="en-US" voice="woman" loop="2">Welcome to Vani</Say>
		<Gather action="/menu" method="GET" numDigits="1" finishOnKey="" timeout="7" actionOnEmptyResult="true">
			<Say>Press one for sales</Say>
			<Pause length="2"/>
		</Gather>
		<Redirect method="GET">https://example.com/next</Redirect>
	</Response>`
	tw, err := ParseTwiML([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if len(tw.steps) != 3 {
		t.Fatalf("steps = %d, want 3", len(tw.steps))
	}
	if tw.steps[0].kind != "say" || tw.steps[0].say == nil {
		t.Fatalf("first step = %#v", tw.steps[0])
	}
	if tw.steps[0].say.Text != "Welcome to Vani" || tw.steps[0].say.Loop != 2 || tw.steps[0].say.Voice != "woman" {
		t.Fatalf("say = %#v", tw.steps[0].say)
	}
	if tw.steps[1].kind != "gather" || tw.steps[1].gather == nil {
		t.Fatalf("second step = %#v", tw.steps[1])
	}
	g := tw.steps[1].gather
	if g.Action != "/menu" || g.Method != http.MethodGet || g.NumDigits != 1 ||
		g.FinishOnKey != "" || g.Timeout != 7 || !g.ActionOnEmptyResult {
		t.Fatalf("gather = %#v", g)
	}
	if len(g.Prompts) != 2 || g.Prompts[0].say == nil || g.Prompts[1].pause == nil {
		t.Fatalf("gather prompts = %#v", g.Prompts)
	}
	if tw.steps[2].kind != "redirect" || tw.steps[2].redirect.URL != "https://example.com/next" ||
		tw.steps[2].redirect.Method != http.MethodGet {
		t.Fatalf("redirect = %#v", tw.steps[2].redirect)
	}
	if tw.Redirect != "https://example.com/next" || tw.RedirectMethod != http.MethodGet {
		t.Fatalf("legacy redirect = %q %q", tw.Redirect, tw.RedirectMethod)
	}
}

func TestResolveTwiMLURL(t *testing.T) {
	cases := []struct {
		base string
		ref  string
		want string
	}{
		{"https://example.com/voice/menu?x=1", "/gather", "https://example.com/gather"},
		{"https://example.com/voice/menu", "next", "https://example.com/voice/next"},
		{"https://example.com/voice/menu", "https://other.test/cb", "https://other.test/cb"},
		{"", "https://other.test/cb", "https://other.test/cb"},
	}
	for _, tc := range cases {
		if got := resolveTwiMLURL(tc.base, tc.ref); got != tc.want {
			t.Errorf("resolveTwiMLURL(%q, %q) = %q, want %q", tc.base, tc.ref, got, tc.want)
		}
	}
}

func TestHandleDTMF(t *testing.T) {
	call := &Call{dtmfCh: make(chan string, 4)}
	call.handleDTMF("7")
	select {
	case digit := <-call.dtmfCh:
		if digit != "7" {
			t.Fatalf("digit = %q, want 7", digit)
		}
	default:
		t.Fatal("digit was not buffered")
	}
}

func TestCollectDTMF(t *testing.T) {
	t.Run("numDigits", func(t *testing.T) {
		ch := make(chan string, 4)
		ch <- "1"
		ch <- "2"
		got := collectDTMF(context.Background(), ch, 2, "#", time.Second)
		if got != "12" {
			t.Fatalf("digits = %q, want 12", got)
		}
	})
	t.Run("finish key", func(t *testing.T) {
		ch := make(chan string, 4)
		ch <- "4"
		ch <- "#"
		got := collectDTMF(context.Background(), ch, 0, "#", time.Second)
		if got != "4" {
			t.Fatalf("digits = %q, want 4", got)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		ch := make(chan string)
		start := time.Now()
		got := collectDTMF(context.Background(), ch, 0, "#", 20*time.Millisecond)
		if got != "" {
			t.Fatalf("digits = %q, want empty", got)
		}
		if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
			t.Fatalf("collect took %s", elapsed)
		}
	})
}

func TestGatherAction(t *testing.T) {
	var gotDigits string
	var gotStatus string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		gotDigits = r.Form.Get("Digits")
		gotStatus = r.Form.Get("CallStatus")
		w.Header().Set("Content-Type", "application/xml")
		_, _ = io.WriteString(w, `<Response><Hangup/></Response>`)
	}))
	defer server.Close()

	srv := &Server{
		http: server.Client(),
		log:  slog.Default(),
		tts:  newTTSEngine(ttsOptions{CacheDir: t.TempDir()}),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	call := &Call{
		SID:        "CAtest",
		AccountSID: "ACtest",
		Direction:  "inbound",
		From:       "+919876543210",
		To:         "sip:+915223569008@example.test",
		state:      CallInProgress,
		dtmfCh:     make(chan string, 4),
		mediaCtx:   ctx,
		mediaStop:  cancel,
		server:     srv,
	}
	tw := &TwiML{
		baseURL: server.URL + "/voice",
		steps: []twimlStep{{
			kind: "gather",
			gather: &gatherVerb{
				Action:      "/menu",
				Method:      http.MethodPost,
				Input:       "dtmf",
				NumDigits:   1,
				FinishOnKey: "#",
				Timeout:     1,
				Prompts: []twimlStep{{
					kind: "say",
					say:  &sayVerb{Text: "Press one for sales", Language: "en-US", Voice: "woman", Loop: 1},
				}},
			},
		}},
	}

	go func() {
		time.Sleep(100 * time.Millisecond)
		call.dtmfCh <- "1"
	}()
	call.executeTwiML(ctx, tw, 0)

	if gotDigits != "1" {
		t.Fatalf("Digits = %q, want 1", gotDigits)
	}
	if gotStatus != CallInProgress {
		t.Fatalf("CallStatus = %q, want %q", gotStatus, CallInProgress)
	}
}
