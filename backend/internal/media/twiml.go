package media

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type TwiML struct {
	Connect        *Stream
	Start          *Stream
	Plays          []Play
	Pauses         []Pause
	Record         *Record
	Hangup         bool
	Reject         string
	Says           []string
	Dial           *Dial
	Forward        *Forward
	Redirect       string
	RedirectMethod string

	baseURL string
	steps   []twimlStep
}

type Forward struct {
	URI string
}

type Stream struct {
	URL            string
	Name           string
	Track          string
	StatusCallback string
	Params         map[string]string
}

type Play struct {
	URL  string
	Loop int
}

type Pause struct {
	Length int
}

type Record struct {
	Action      string
	Method      string
	FinishOnKey string
	MaxLength   int
	Timeout     int
	PlayBeep    bool
}

type Dial struct {
	Sip     string
	Number  string
	Timeout int
}

type sayVerb struct {
	Text     string
	Language string
	Voice    string
	Loop     int
}

type gatherVerb struct {
	Action              string
	Method              string
	Input               string
	NumDigits           int
	FinishOnKey         string
	Timeout             int
	ActionOnEmptyResult bool
	Prompts             []twimlStep
}

type redirectVerb struct {
	URL    string
	Method string
}

type twimlStep struct {
	kind     string
	say      *sayVerb
	play     *Play
	pause    *Pause
	gather   *gatherVerb
	stream   *Stream
	sendOnly bool
	record   *Record
	redirect *redirectVerb
	reject   string
	forward  *Forward
}

type xmlNode struct {
	XMLName xml.Name
	Attrs   []xml.Attr `xml:",any,attr"`
	Nodes   []xmlNode  `xml:",any"`
	Text    string     `xml:",chardata"`
}

func (n xmlNode) attr(name string) string {
	for _, a := range n.Attrs {
		if strings.EqualFold(a.Name.Local, name) {
			return a.Value
		}
	}
	return ""
}

func (n xmlNode) hasAttr(name string) bool {
	for _, a := range n.Attrs {
		if strings.EqualFold(a.Name.Local, name) {
			return true
		}
	}
	return false
}

func (n xmlNode) children(name string) []xmlNode {
	var out []xmlNode
	for _, child := range n.Nodes {
		if strings.EqualFold(child.XMLName.Local, name) {
			out = append(out, child)
		}
	}
	return out
}

func (n xmlNode) first(name string) *xmlNode {
	for i := range n.Nodes {
		if strings.EqualFold(n.Nodes[i].XMLName.Local, name) {
			return &n.Nodes[i]
		}
	}
	return nil
}

func (n xmlNode) textContent() string {
	var b strings.Builder
	b.WriteString(n.Text)
	for _, child := range n.Nodes {
		b.WriteString(child.textContent())
	}
	return strings.TrimSpace(b.String())
}

func ParseTwiML(body []byte) (*TwiML, error) {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return nil, errors.New("empty TwiML response")
	}
	var root xmlNode
	if err := xml.Unmarshal([]byte(trimmed), &root); err != nil {
		return nil, fmt.Errorf("invalid TwiML: %w", err)
	}
	tw := &TwiML{}

	// Accept both <Response> and a bare TwiML verb as root.
	nodes := root.Nodes
	if !strings.EqualFold(root.XMLName.Local, "Response") {
		nodes = []xmlNode{root}
	}
	for _, node := range nodes {
		tw.addNode(node)
	}
	return tw, nil
}

func (tw *TwiML) addNode(node xmlNode) {
	switch strings.ToLower(node.XMLName.Local) {
	case "connect":
		if stream := node.first("stream"); stream != nil {
			tw.Connect = parseStream(*stream)
			tw.steps = append(tw.steps, twimlStep{kind: "stream", stream: tw.Connect})
		}
	case "start":
		if stream := node.first("stream"); stream != nil {
			tw.Start = parseStream(*stream)
			tw.steps = append(tw.steps, twimlStep{kind: "stream", stream: tw.Start, sendOnly: true})
		}
	case "stream":
		tw.Connect = parseStream(node)
		tw.steps = append(tw.steps, twimlStep{kind: "stream", stream: tw.Connect})
	case "say":
		if say := parseSayNode(node); say != nil {
			tw.Says = append(tw.Says, say.Text)
			tw.steps = append(tw.steps, twimlStep{kind: "say", say: say})
		}
	case "play":
		play := parsePlayNode(node)
		if play.URL != "" {
			tw.Plays = append(tw.Plays, *play)
			tw.steps = append(tw.steps, twimlStep{kind: "play", play: play})
		}
	case "pause":
		pause := parsePauseNode(node)
		tw.Pauses = append(tw.Pauses, *pause)
		tw.steps = append(tw.steps, twimlStep{kind: "pause", pause: pause})
	case "gather":
		tw.steps = append(tw.steps, twimlStep{kind: "gather", gather: parseGatherNode(node)})
	case "record":
		maxLen, _ := strconv.Atoi(node.attr("maxLength"))
		timeout, _ := strconv.Atoi(node.attr("timeout"))
		tw.Record = &Record{
			Action:      node.attr("action"),
			Method:      node.attr("method"),
			FinishOnKey: node.attr("finishOnKey"),
			MaxLength:   maxLen,
			Timeout:     timeout,
			PlayBeep:    strings.EqualFold(node.attr("playBeep"), "true"),
		}
		tw.steps = append(tw.steps, twimlStep{kind: "record", record: tw.Record})
	case "hangup":
		tw.Hangup = true
		tw.steps = append(tw.steps, twimlStep{kind: "hangup"})
	case "reject":
		reason := node.attr("reason")
		if reason == "" {
			reason = "rejected"
		}
		tw.Reject = reason
		tw.steps = append(tw.steps, twimlStep{kind: "reject", reject: reason})
	case "dial":
		timeout, _ := strconv.Atoi(node.attr("timeout"))
		dial := &Dial{Timeout: timeout}
		if sip := node.first("sip"); sip != nil {
			dial.Sip = strings.TrimSpace(sip.Text)
		} else if number := node.first("number"); number != nil {
			dial.Number = strings.TrimSpace(number.Text)
		}
		if dial.Sip != "" || dial.Number != "" {
			tw.Dial = dial
			tw.steps = append(tw.steps, twimlStep{kind: "dial"})
		}
	case "redirect":
		redirect := parseRedirectNode(node)
		if redirect.URL != "" {
			tw.Redirect = redirect.URL
			tw.RedirectMethod = redirect.Method
			tw.steps = append(tw.steps, twimlStep{kind: "redirect", redirect: redirect})
		}
	case "forward":
		uri := strings.TrimSpace(node.attr("to"))
		if uri == "" {
			uri = strings.TrimSpace(node.textContent())
		}
		if uri != "" {
			tw.Forward = &Forward{URI: uri}
			tw.steps = append(tw.steps, twimlStep{kind: "forward", forward: tw.Forward})
		}
	}
}

func parseSayNode(node xmlNode) *sayVerb {
	text := node.textContent()
	if text == "" {
		return nil
	}
	loop := 1
	if value, err := strconv.Atoi(node.attr("loop")); err == nil && value > 0 {
		loop = value
	}
	return &sayVerb{
		Text:     text,
		Language: node.attr("language"),
		Voice:    node.attr("voice"),
		Loop:     loop,
	}
}

func parsePlayNode(node xmlNode) *Play {
	loop := 1
	if value, err := strconv.Atoi(node.attr("loop")); err == nil && value > 0 {
		loop = value
	}
	return &Play{URL: strings.TrimSpace(node.textContent()), Loop: loop}
}

func parsePauseNode(node xmlNode) *Pause {
	length := 1
	if value, err := strconv.Atoi(node.attr("length")); err == nil && value > 0 {
		length = value
	}
	return &Pause{Length: length}
}

func parseGatherNode(node xmlNode) *gatherVerb {
	g := &gatherVerb{
		Action:      strings.TrimSpace(node.attr("action")),
		Method:      strings.ToUpper(strings.TrimSpace(node.attr("method"))),
		Input:       strings.ToLower(strings.TrimSpace(node.attr("input"))),
		FinishOnKey: "#",
		Timeout:     5,
	}
	if g.Method != http.MethodGet {
		g.Method = http.MethodPost
	}
	if g.Input == "" {
		g.Input = "dtmf"
	}
	if value, err := strconv.Atoi(node.attr("numDigits")); err == nil && value > 0 {
		g.NumDigits = value
	}
	if node.hasAttr("finishOnKey") {
		g.FinishOnKey = node.attr("finishOnKey")
	}
	if value, err := strconv.Atoi(node.attr("timeout")); err == nil && value > 0 {
		g.Timeout = value
	}
	g.ActionOnEmptyResult = strings.EqualFold(node.attr("actionOnEmptyResult"), "true")
	for _, child := range node.Nodes {
		switch strings.ToLower(child.XMLName.Local) {
		case "say":
			if say := parseSayNode(child); say != nil {
				g.Prompts = append(g.Prompts, twimlStep{kind: "say", say: say})
			}
		case "play":
			play := parsePlayNode(child)
			if play.URL != "" {
				g.Prompts = append(g.Prompts, twimlStep{kind: "play", play: play})
			}
		case "pause":
			g.Prompts = append(g.Prompts, twimlStep{kind: "pause", pause: parsePauseNode(child)})
		}
	}
	return g
}

func parseRedirectNode(node xmlNode) *redirectVerb {
	method := strings.ToUpper(strings.TrimSpace(node.attr("method")))
	if method != http.MethodGet {
		method = http.MethodPost
	}
	return &redirectVerb{URL: strings.TrimSpace(node.textContent()), Method: method}
}

func parseStream(node xmlNode) *Stream {
	s := &Stream{
		URL:            strings.TrimSpace(node.attr("url")),
		Name:           node.attr("name"),
		Track:          node.attr("track"),
		StatusCallback: node.attr("statusCallback"),
		Params:         map[string]string{},
	}
	for _, param := range node.children("parameter") {
		name := param.attr("name")
		if name != "" {
			s.Params[name] = param.attr("value")
		}
	}
	if s.Name == "" {
		s.Name = "vani"
	}
	if s.Track == "" {
		s.Track = "inbound"
	}
	return s
}

// FetchTwiML retrieves and parses a TwiML document from a customer URL.
func FetchTwiML(ctx context.Context, client *http.Client, endpoint, method string, params url.Values) (*TwiML, []byte, error) {
	if strings.TrimSpace(endpoint) == "" {
		return nil, nil, errors.New("TwiML URL is empty")
	}
	method = strings.ToUpper(strings.TrimSpace(method))
	if method != http.MethodGet && method != http.MethodPost {
		method = http.MethodPost
	}

	var req *http.Request
	var err error
	if method == http.MethodGet {
		u, parseErr := url.Parse(endpoint)
		if parseErr != nil {
			return nil, nil, parseErr
		}
		q := u.Query()
		for key, values := range params {
			for _, value := range values {
				q.Add(key, value)
			}
		}
		u.RawQuery = q.Encode()
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	} else {
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(params.Encode()))
		if err == nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
	}
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Accept", "application/xml, text/xml, */*")
	req.Header.Set("User-Agent", "Vani/1.0")

	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, body, fmt.Errorf("TwiML URL returned HTTP %d", resp.StatusCode)
	}
	tw, err := ParseTwiML(body)
	if err != nil {
		return nil, body, err
	}
	tw.baseURL = endpoint
	return tw, body, nil
}

func resolveTwiMLURL(base, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ""
	}
	parsed, err := url.Parse(ref)
	if err == nil && parsed.IsAbs() {
		return parsed.String()
	}
	if base == "" {
		return ref
	}
	baseURL, err := url.Parse(base)
	if err != nil {
		return ref
	}
	relative, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	return baseURL.ResolveReference(relative).String()
}

func twilioHTTPClient() *http.Client {
	return &http.Client{Timeout: 12 * time.Second}
}
