package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/shivam1608/vani/backend/internal/media"
	"github.com/shivam1608/vani/backend/internal/store"
)

const (
	routingInbound  = "inbound"
	routingOutbound = "outbound"

	settingBypassInbound  = "routing.inbound.bypass"
	settingBypassOutbound = "routing.outbound.bypass"
)

type routeDefault struct {
	Action string `json:"action"`
	URL    string `json:"url"`
	Stream string `json:"stream"`
}

func (a *App) routingBypass(direction string) bool {
	key := settingBypassInbound
	if direction == routingOutbound {
		key = settingBypassOutbound
	}
	value, ok, err := a.store.GetSetting(key)
	if err != nil || !ok {
		return true
	}
	return value != "0"
}

func (a *App) setRoutingBypass(direction string, bypass bool) error {
	key := settingBypassInbound
	if direction == routingOutbound {
		key = settingBypassOutbound
	}
	value := "0"
	if bypass {
		value = "1"
	}
	return a.store.SetSetting(key, value)
}

func (a *App) routingDefault(direction string) routeDefault {
	urlKey, streamKey := settingInboundURL, settingInboundStream
	if direction == routingOutbound {
		urlKey, streamKey = settingOutboundURL, settingOutboundStreamURL
	}
	if direction == routingInbound {
		if value, _, _ := a.store.GetSetting(settingInboundSoftphone); value == "1" {
			return routeDefault{Action: "softphone"}
		}
	}
	endpoint, _, _ := a.store.GetSetting(urlKey)
	stream, _, _ := a.store.GetSetting(streamKey)
	endpoint = strings.TrimSpace(endpoint)
	stream = strings.TrimSpace(stream)
	switch {
	case endpoint != "":
		return routeDefault{Action: "twiml_url", URL: endpoint}
	case stream != "":
		return routeDefault{Action: "stream", Stream: stream}
	default:
		return routeDefault{Action: "pass"}
	}
}

func (a *App) inboundSoftphoneDirect() bool {
	if a.routingBypass(routingInbound) {
		return false
	}
	rules, err := a.store.ListRoutes(routingInbound)
	if err != nil || len(rules) > 0 {
		return false
	}
	return a.routingDefault(routingInbound).Action == "softphone"
}

func (a *App) refreshInboundRouting() {
	if a.sipd == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = a.applyConfigNow(ctx)
	}()
}

func (a *App) setRoutingDefault(direction, action, endpoint, stream string) error {
	action = strings.ToLower(strings.TrimSpace(action))
	endpoint = strings.TrimSpace(endpoint)
	stream = strings.TrimSpace(stream)
	switch action {
	case "pass":
		endpoint, stream = "", ""
	case "twiml_url":
		if !validHTTPURL(endpoint) {
			return errors.New("TwiML URL must start with http:// or https://")
		}
		stream = ""
	case "stream":
		if !validStreamURL(stream) {
			return errors.New("Stream URL must start with ws:// or wss://")
		}
		endpoint = ""
	case "softphone":
		if direction != routingInbound {
			return errors.New("Softphone fallback is only supported for inbound routing")
		}
		endpoint, stream = "", ""
	default:
		return errors.New("Invalid default action")
	}

	urlKey, streamKey := settingInboundURL, settingInboundStream
	if direction == routingOutbound {
		urlKey, streamKey = settingOutboundURL, settingOutboundStreamURL
	}
	if err := a.store.SetSetting(urlKey, endpoint); err != nil {
		return err
	}
	if err := a.store.SetSetting(streamKey, stream); err != nil {
		return err
	}
	if direction == routingInbound {
		value := "0"
		if action == "softphone" {
			value = "1"
		}
		if err := a.store.SetSetting(settingInboundSoftphone, value); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) routingConfig(direction string) map[string]any {
	rules, _ := a.store.ListRoutes(direction)
	if rules == nil {
		rules = []store.Route{}
	}
	return map[string]any{
		"bypass":  a.routingBypass(direction),
		"default": a.routingDefault(direction),
		"rules":   rules,
	}
}

func (a *App) handleRouting(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		routingInbound:  a.routingConfig(routingInbound),
		routingOutbound: a.routingConfig(routingOutbound),
	})
}

func (a *App) handleInternalRoute(w http.ResponseWriter, r *http.Request) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil || !ip.IsLoopback() {
		writeError(w, http.StatusForbidden, "Local requests only")
		return
	}
	var body struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	action := "media"
	fallback := a.routingDefault(routingInbound).Action
	if a.routingBypass(routingInbound) {
		if fallback == "softphone" {
			action = "softphone"
		}
	} else if route := a.matchRoute(routingInbound, body.From, body.To); route != nil {
		if route.Action == "softphone" || (route.Action == "fallback" && fallback == "softphone") {
			action = "softphone"
		}
	} else if fallback == "softphone" {
		action = "softphone"
	}
	writeJSON(w, http.StatusOK, map[string]any{"action": action})
}

func (a *App) handleUpdateRoutingDefault(w http.ResponseWriter, r *http.Request) {
	direction, ok := routingDirection(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid routing direction")
		return
	}
	var body routeDefault
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	wasDirect := direction == routingInbound && a.inboundSoftphoneDirect()
	if err := a.setRoutingDefault(direction, body.Action, body.URL, body.Stream); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if direction == routingInbound && wasDirect != a.inboundSoftphoneDirect() {
		a.refreshInboundRouting()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "default": a.routingDefault(direction)})
}

func (a *App) handleUpdateRoutingBypass(w http.ResponseWriter, r *http.Request) {
	direction, ok := routingDirection(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid routing direction")
		return
	}
	var body struct {
		Bypass bool `json:"bypass"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	wasDirect := direction == routingInbound && a.inboundSoftphoneDirect()
	if err := a.setRoutingBypass(direction, body.Bypass); err != nil {
		writeError(w, http.StatusInternalServerError, "Could not save routing state")
		return
	}
	if direction == routingInbound && wasDirect != a.inboundSoftphoneDirect() {
		a.refreshInboundRouting()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "bypass": body.Bypass})
}

func (a *App) handleCreateRoutingRule(w http.ResponseWriter, r *http.Request) {
	direction, ok := routingDirection(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid routing direction")
		return
	}
	var route store.Route
	if err := readJSON(r, &route); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	route.Direction = direction
	if err := validateRoute(&route); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	count, _ := a.store.CountRoutes(direction)
	wasDirect := direction == routingInbound && a.inboundSoftphoneDirect()
	if err := a.store.CreateRoute(&route); err != nil {
		writeError(w, http.StatusInternalServerError, "Could not create the rule")
		return
	}
	if count == 0 {
		_ = a.setRoutingBypass(direction, false)
	}
	if direction == routingInbound && wasDirect != a.inboundSoftphoneDirect() {
		a.refreshInboundRouting()
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"ok":     true,
		"rule":   route,
		"bypass": a.routingBypass(direction),
	})
}

func (a *App) handleUpdateRoutingRule(w http.ResponseWriter, r *http.Request) {
	direction, ok := routingDirection(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid routing direction")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "Invalid rule id")
		return
	}
	var route store.Route
	if err := readJSON(r, &route); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	route.ID = id
	route.Direction = direction
	if err := validateRoute(&route); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := a.store.UpdateRoute(&route); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "Rule not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "Could not update the rule")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "rule": route})
}

func (a *App) handleDeleteRoutingRule(w http.ResponseWriter, r *http.Request) {
	direction, ok := routingDirection(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid routing direction")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "Invalid rule id")
		return
	}
	wasDirect := direction == routingInbound && a.inboundSoftphoneDirect()
	if err := a.store.DeleteRoute(direction, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "Rule not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "Could not delete the rule")
		return
	}
	count, _ := a.store.CountRoutes(direction)
	if count == 0 {
		_ = a.setRoutingBypass(direction, true)
	}
	if direction == routingInbound && wasDirect != a.inboundSoftphoneDirect() {
		a.refreshInboundRouting()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"bypass": a.routingBypass(direction),
	})
}

func (a *App) handleReorderRoutingRules(w http.ResponseWriter, r *http.Request) {
	direction, ok := routingDirection(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid routing direction")
		return
	}
	var body struct {
		IDs []int64 `json:"ids"`
	}
	if err := readJSON(r, &body); err != nil || len(body.IDs) == 0 {
		writeError(w, http.StatusBadRequest, "Invalid rule order")
		return
	}
	if err := a.store.ReorderRoutes(direction, body.IDs); err != nil {
		writeError(w, http.StatusInternalServerError, "Could not reorder the rules")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "rules": a.routingConfig(direction)["rules"]})
}

func (a *App) handleTestRouting(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Direction string `json:"direction"`
		From      string `json:"from"`
		To        string `json:"to"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	direction := strings.ToLower(strings.TrimSpace(body.Direction))
	if direction != routingInbound && direction != routingOutbound {
		writeError(w, http.StatusBadRequest, "Invalid routing direction")
		return
	}
	matched := a.matchRoute(direction, body.From, body.To)
	writeJSON(w, http.StatusOK, map[string]any{
		"bypass":  a.routingBypass(direction),
		"matched": matched,
		"default": a.routingDefault(direction),
	})
}

func (a *App) selectRoute(direction, from, to string) *store.Route {
	if a.routingBypass(direction) {
		return nil
	}
	return a.matchRoute(direction, from, to)
}

func (a *App) matchRoute(direction, from, to string) *store.Route {
	rules, err := a.store.ListRoutes(direction)
	if err != nil {
		return nil
	}
	for i := range rules {
		route := &rules[i]
		if !route.Enabled {
			continue
		}
		if matchRouteValue(route.FromMode, route.MatchFrom, from) &&
			matchRouteValue(route.ToMode, route.MatchTo, to) {
			return route
		}
	}
	return nil
}

func (a *App) logRoutingEvent(direction, sid string, route *store.Route) {
	if route == nil {
		return
	}
	a.store.AddEvent("routing", sid, map[string]any{
		"direction":  direction,
		"rule_id":    route.ID,
		"rule_name":  route.Name,
		"action":     route.Action,
		"match_from": route.MatchFrom,
		"match_to":   route.MatchTo,
	})
}

func routingDirection(r *http.Request) (string, bool) {
	direction := strings.ToLower(strings.TrimSpace(r.PathValue("direction")))
	return direction, direction == routingInbound || direction == routingOutbound
}

func validateRoute(route *store.Route) error {
	route.Name = strings.TrimSpace(route.Name)
	if route.Name == "" {
		return errors.New("Rule name is required")
	}
	if len(route.Name) > 80 {
		return errors.New("Rule name is too long")
	}

	route.FromMode = normalizeMatchMode(route.FromMode)
	route.ToMode = normalizeMatchMode(route.ToMode)
	if route.FromMode == "" {
		return errors.New("Invalid caller match mode")
	}
	if route.ToMode == "" {
		return errors.New("Invalid dialed match mode")
	}
	route.MatchFrom = strings.TrimSpace(route.MatchFrom)
	route.MatchTo = strings.TrimSpace(route.MatchTo)
	if err := validateMatch(route.FromMode, route.MatchFrom, "caller number"); err != nil {
		return err
	}
	if err := validateMatch(route.ToMode, route.MatchTo, "dialed number"); err != nil {
		return err
	}

	route.Action = strings.ToLower(strings.TrimSpace(route.Action))
	route.StreamURL = strings.TrimSpace(route.StreamURL)
	route.TwiMLURL = strings.TrimSpace(route.TwiMLURL)
	route.InlineTwiML = strings.TrimSpace(route.InlineTwiML)
	route.RejectReason = strings.TrimSpace(route.RejectReason)
	route.SIPURI = strings.TrimSpace(route.SIPURI)

	switch route.Action {
	case "fallback":
		route.StreamURL, route.TwiMLURL, route.InlineTwiML, route.RejectReason, route.SIPURI = "", "", "", "", ""
	case "stream":
		if !validStreamURL(route.StreamURL) {
			return errors.New("Stream URL must start with ws:// or wss://")
		}
		route.TwiMLURL, route.InlineTwiML, route.RejectReason, route.SIPURI = "", "", "", ""
	case "twiml_url":
		if !validHTTPURL(route.TwiMLURL) {
			return errors.New("TwiML URL must start with http:// or https://")
		}
		route.StreamURL, route.InlineTwiML, route.RejectReason, route.SIPURI = "", "", "", ""
	case "inline_twiml":
		if route.InlineTwiML == "" {
			return errors.New("Inline TwiML is required")
		}
		if _, err := media.ParseTwiML([]byte(route.InlineTwiML)); err != nil {
			return fmt.Errorf("inline TwiML is invalid: %w", err)
		}
		route.StreamURL, route.TwiMLURL, route.RejectReason, route.SIPURI = "", "", "", ""
	case "reject":
		if route.RejectReason == "" {
			route.RejectReason = "rejected"
		}
		route.StreamURL, route.TwiMLURL, route.InlineTwiML, route.SIPURI = "", "", "", ""
	case "forward":
		if route.Direction != routingInbound {
			return errors.New("SIP forwarding is only supported for inbound rules")
		}
		if !validSIPURI(route.SIPURI) {
			return errors.New("Forward URI must be a sip: URI with a host")
		}
		route.StreamURL, route.TwiMLURL, route.InlineTwiML, route.RejectReason = "", "", "", ""
	case "softphone":
		if route.Direction != routingInbound {
			return errors.New("Softphone routing is only supported for inbound rules")
		}
		route.StreamURL, route.TwiMLURL, route.InlineTwiML, route.RejectReason, route.SIPURI = "", "", "", "", ""
	default:
		return errors.New("Invalid rule action")
	}
	return nil
}

func normalizeMatchMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "any":
		return "any"
	case "exact":
		return "exact"
	case "prefix":
		return "prefix"
	case "regex":
		return "regex"
	default:
		return ""
	}
}

func validateMatch(mode, value, label string) error {
	if mode == "any" {
		return nil
	}
	if value == "" {
		return fmt.Errorf("%s is required", label)
	}
	if mode == "regex" {
		if _, err := regexp.Compile(value); err != nil {
			return fmt.Errorf("%s regex is invalid: %w", label, err)
		}
	}
	return nil
}

func matchRouteValue(mode, pattern, value string) bool {
	mode = normalizeMatchMode(mode)
	pattern = strings.TrimSpace(pattern)
	if mode == "any" {
		return true
	}
	if pattern == "" {
		return false
	}
	switch mode {
	case "exact":
		return normalizeRoutingNumber(pattern) == normalizeRoutingNumber(value)
	case "prefix":
		pattern = normalizeRoutingNumber(pattern)
		return pattern != "" && strings.HasPrefix(normalizeRoutingNumber(value), pattern)
	case "regex":
		re, err := regexp.Compile(pattern)
		return err == nil && re.MatchString(strings.TrimSpace(value))
	default:
		return false
	}
}

func normalizeRoutingNumber(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	if strings.HasPrefix(value, "sip:") || strings.HasPrefix(value, "sips:") {
		if index := strings.Index(value, ":"); index >= 0 {
			value = value[index+1:]
		}
		if index := strings.Index(value, "@"); index >= 0 {
			value = value[:index]
		}
	}
	var b strings.Builder
	for _, char := range value {
		if unicode.IsDigit(char) || char == '+' || char == '*' || char == '#' {
			b.WriteRune(char)
		}
	}
	return b.String()
}

func validHTTPURL(value string) bool {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil {
		return false
	}
	return (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != ""
}

func validStreamURL(value string) bool {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil {
		return false
	}
	return (parsed.Scheme == "ws" || parsed.Scheme == "wss") && parsed.Host != ""
}

func validSIPURI(value string) bool {
	value = strings.TrimSpace(value)
	if !strings.HasPrefix(strings.ToLower(value), "sip:") {
		return false
	}
	rest := strings.TrimSpace(value[4:])
	rest = strings.Trim(rest, "<>")
	if rest == "" || strings.HasPrefix(rest, "@") {
		return false
	}
	if index := strings.Index(rest, ";"); index >= 0 {
		rest = rest[:index]
	}
	host := rest
	if index := strings.Index(rest, "@"); index >= 0 {
		host = rest[index+1:]
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return false
	}
	if strings.Contains(host, ":") {
		_, portText, err := net.SplitHostPort(host)
		if err != nil {
			return false
		}
		port, err := strconv.Atoi(portText)
		if err != nil || port <= 0 || port > 65535 {
			return false
		}
	}
	return true
}
