package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type pollConfig struct {
	Endpoint, Username, Password    string
	IntervalSeconds, TimeoutSeconds int
	Pro4Preview                     bool
}
type sample struct {
	ID, Name string
	Values   map[string]any
	Observed time.Time
	Err      error
}
type pollError struct {
	reason     string
	retryAfter time.Duration
}

func (e *pollError) Error() string { return e.reason }
func seconds(v map[string]any, k string, defaultValue, min, max int) (int, error) {
	raw, ok := v[k]
	if !ok || raw == nil {
		return defaultValue, nil
	}
	var i int
	switch n := raw.(type) {
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) || math.Trunc(n) != n || n < float64(min) || n > float64(max) {
			return 0, fmt.Errorf("invalid %s", k)
		}
		i = int(n)
	case int:
		i = n
	case string:
		var e error
		i, e = strconv.Atoi(n)
		if e != nil {
			return 0, fmt.Errorf("invalid %s", k)
		}
	case json.Number:
		n64, e := n.Int64()
		if e != nil || n64 < int64(min) || n64 > int64(max) {
			return 0, fmt.Errorf("invalid %s", k)
		}
		i = int(n64)
	default:
		return 0, fmt.Errorf("invalid %s", k)
	}
	if i < min || i > max {
		return 0, fmt.Errorf("invalid %s", k)
	}
	return i, nil
}
func parseConfig(v map[string]any) (pollConfig, error) {
	c := pollConfig{Username: value(v, "username")}
	if c.Username == "" {
		c.Username = "admin"
	}
	c.Password, _ = v["password"].(string)
	endpoint := value(v, "base_url")
	u, e := url.Parse(endpoint)
	if e != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" || (u.Path != "" && u.Path != "/") || u.RawPath != "" || u.Opaque != "" {
		return c, errors.New("base_url must be an absolute HTTP(S) origin only; no path, query, credentials, fragment")
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && blockedAddress(ip) {
		return c, errors.New("forbidden address")
	}
	if len(endpoint) > 512 || strings.ContainsAny(endpoint, "\r\n\t ") {
		return c, errors.New("invalid base_url")
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return c, errors.New("invalid port")
		}
	}
	c.Endpoint = u.Scheme + "://" + strings.ToLower(u.Host)
	if c.Password == "" || len(c.Password) > 1024 || c.Username != "admin" || strings.ContainsAny(c.Password, "\r\n") {
		return c, errors.New("admin and configured password required")
	}
	if c.IntervalSeconds, e = seconds(v, "interval_seconds", 30, 10, 86400); e != nil {
		return c, e
	}
	if c.TimeoutSeconds, e = seconds(v, "timeout_seconds", 15, 1, 30); e != nil {
		return c, e
	}
	if raw, exists := v["pro4_preview"]; exists {
		flag, ok := raw.(bool)
		if !ok {
			return c, errors.New("invalid pro4_preview flag")
		}
		c.Pro4Preview = flag
	}
	return c, nil
}
func groupKey(c pollConfig) string {
	b, _ := json.Marshal(c)
	v := sha256.Sum256(b)
	return hex.EncodeToString(v[:])
}
func deviceNumber(_ pollConfig, id string) string {
	v := sha256.Sum256([]byte("sonoff-local\x00" + id))
	return "sonoff-" + hex.EncodeToString(v[:12])
}

var deviceIDPattern = regexp.MustCompile("^sonoff(mini1gsp|pro2gsp|pro4gsp)-[0-9a-f]{12}$")
var remotePattern = regexp.MustCompile("^[0-9a-f]{12}/channel:[1-4]$")
var digestToken = regexp.MustCompile(`^([A-Za-z0-9_-]+)\s*=\s*(?:"([^"\\\r\n]*)"|([^,\s"]+))\s*(?:,\s*|$)`)
var digestSafe = regexp.MustCompile(`^[A-Za-z0-9_./+=:-]{1,512}$`)

func hash(v string) string { b := sha256.Sum256([]byte(v)); return hex.EncodeToString(b[:]) }
func digestHeader(challenge, realm, uri, password string) (string, error) {
	// RFC 7616 SHA-256 qop=auth; no MD5, no downgrades or arbitrary methods.
	if len(challenge) > 4096 || !strings.HasPrefix(challenge, "Digest ") || password == "" {
		return "", errors.New("unsupported digest challenge")
	}
	rest := strings.TrimSpace(strings.TrimPrefix(challenge, "Digest "))
	fields := map[string]string{}
	for rest != "" {
		m := digestToken.FindStringSubmatch(rest)
		if m == nil {
			return "", errors.New("invalid digest challenge")
		}
		key := strings.ToLower(m[1])
		if _, dup := fields[key]; dup {
			return "", errors.New("duplicate digest field")
		}
		val := m[2]
		if val == "" {
			val = m[3]
		}
		fields[key] = val
		rest = strings.TrimSpace(rest[len(m[0]):])
	}
	if (realm != "" && fields["realm"] != realm) || !deviceIDPattern.MatchString(fields["realm"]) || !digestSafe.MatchString(fields["realm"]) || !digestSafe.MatchString(fields["nonce"]) || !strings.EqualFold(fields["algorithm"], "SHA-256") || fields["qop"] != "auth" {
		return "", errors.New("unsupported digest realm/algorithm/qop")
	}
	if fields["userhash"] == "true" {
		return "", errors.New("unsupported digest username hash")
	}
	realm = fields["realm"]
	var random [16]byte
	if _, e := rand.Read(random[:]); e != nil {
		return "", errors.New("client nonce generation failed")
	}
	cn := hex.EncodeToString(random[:])
	n := fields["nonce"]
	nc := "00000001"
	response := hash(hash("admin:"+realm+":"+password) + ":" + n + ":" + nc + ":" + cn + ":auth:" + hash("POST:"+uri))
	header := fmt.Sprintf(`Digest username="admin", realm="%s", nonce="%s", uri="%s", algorithm=SHA-256, response="%s", qop=auth, nc=%s, cnonce="%s"`, realm, n, uri, response, nc, cn)
	if v := fields["opaque"]; v != "" {
		if !digestSafe.MatchString(v) {
			return "", errors.New("invalid digest opaque")
		}
		header += fmt.Sprintf(`, opaque="%s"`, v)
	}
	return header, nil
}

func number(v any) (float64, bool) {
	switch x := v.(type) {
	case json.Number:
		n, e := x.Float64()
		return n, e == nil && !math.IsNaN(n) && !math.IsInf(n, 0)
	case float64:
		return x, !math.IsNaN(x) && !math.IsInf(x, 0)
	default:
		return 0, false
	}
}
func stringv(v any) string       { s, _ := v.(string); return s }
func asMap(v any) map[string]any { m, _ := v.(map[string]any); return m }

const rpcSrc = "thingspanel"

func rpc(ctx context.Context, c pollConfig, client *http.Client, method string, channel, requestID int, realm string, now time.Time) (map[string]any, error) {
	// All method names and wire IDs originate from compile-time allowlist/model mapping.
	if method != "Sonoff.GetDeviceInfo" && method != "Switch.GetStatus" && method != "Meter.GetStatus" {
		return nil, errors.New("read-only RPC method denied")
	}
	params := map[string]any{}
	if method != "Sonoff.GetDeviceInfo" {
		if channel < 0 || channel > 3 {
			return nil, errors.New("invalid channel")
		}
		params["id"] = channel
	}
	data, e := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": requestID, "src": rpcSrc, "method": method, "params": params})
	if e != nil {
		return nil, errors.New("invalid request frame")
	}
	makeReq := func(auth string) (*http.Request, error) {
		req, e := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint+"/rpc", bytes.NewReader(data))
		if e != nil {
			return nil, errors.New("request construction failed")
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		return req, nil
	}
	req, e := makeReq("")
	if e != nil {
		return nil, e
	}
	resp, e := client.Do(req)
	if e != nil {
		return nil, errors.New("RPC network/TLS/timeout")
	}
	authenticated := false
	challengeRealm := ""
	if resp.StatusCode == 401 {
		header, err := digestHeader(resp.Header.Get("WWW-Authenticate"), realm, "/rpc", c.Password)
		resp.Body.Close()
		if err != nil {
			return nil, &pollError{"unsupported authentication challenge", time.Minute}
		}
		// Bind initial transport challenge to returned identity even if it precedes public info.
		for _, match := range regexp.MustCompile(`realm="([^"]+)"`).FindAllStringSubmatch(header, -1) {
			challengeRealm = match[1]
		}
		req, e = makeReq(header)
		if e != nil {
			return nil, e
		}
		resp, e = client.Do(req)
		if e != nil {
			return nil, errors.New("authenticated RPC failed")
		}
		authenticated = true
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		pe := &pollError{reason: fmt.Sprintf("HTTP status %d", resp.StatusCode)}
		if resp.StatusCode == 401 || resp.StatusCode == 403 {
			pe.retryAfter = time.Minute
		}
		if resp.StatusCode == 429 || resp.StatusCode == 503 {
			raw := resp.Header.Get("Retry-After")
			if n, e := strconv.Atoi(raw); e == nil && n > 0 && n <= 86400 {
				pe.retryAfter = time.Duration(n) * time.Second
			} else if t, e := http.ParseTime(raw); e == nil && t.After(now) {
				pe.retryAfter = t.Sub(now)
			}
		}
		return nil, pe
	}
	if method != "Sonoff.GetDeviceInfo" && !authenticated {
		return nil, &pollError{"protected RPC did not authenticate", time.Minute}
	}
	const max = 256 << 10
	raw, e := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if e != nil || len(raw) > max {
		return nil, errors.New("RPC response size limit")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var frame map[string]any
	if dec.Decode(&frame) != nil || frame == nil || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("invalid RPC response JSON")
	}
	id, ok := number(frame["id"])
	if !ok || id != float64(requestID) {
		return nil, errors.New("RPC response ID mismatch")
	}
	src := stringv(frame["src"])
	if !deviceIDPattern.MatchString(src) || (realm != "" && src != realm) || (challengeRealm != "" && src != challengeRealm) {
		return nil, errors.New("RPC response source mismatch")
	}
	if dst, exists := frame["dst"]; exists && dst != rpcSrc {
		return nil, errors.New("RPC response destination mismatch")
	}
	// Sonoff RPC errors are HTTP 200. Never interpret them as measurements.
	if _, exists := frame["error"]; exists {
		return nil, &pollError{"device RPC error", time.Minute}
	}
	result := asMap(frame["result"])
	if result == nil {
		return nil, errors.New("missing RPC result")
	}
	if method == "Sonoff.GetDeviceInfo" && stringv(result["id"]) != src {
		return nil, errors.New("device info identity mismatch")
	}
	if method != "Sonoff.GetDeviceInfo" {
		id, ok := number(result["id"])
		if !ok || id != float64(channel) {
			return nil, errors.New("RPC component ID mismatch")
		}
	}
	return result, nil
}

type modelProfile struct {
	family        string
	count, offset int
	energyScale   float64
}

func identity(info map[string]any, c pollConfig) (string, string, modelProfile, error) {
	empty := modelProfile{}
	id := stringv(info["id"])
	if !deviceIDPattern.MatchString(id) {
		return "", "", empty, errors.New("unsupported Sonoff model identity")
	}
	mac := strings.ToLower(strings.ReplaceAll(stringv(info["mac"]), ":", ""))
	if !strings.HasSuffix(id, "-"+mac) || len(mac) != 12 {
		return "", "", empty, errors.New("Sonoff MAC mismatch")
	}
	model := strings.ToUpper(stringv(info["model"]))
	if model == "" || len(model) > 100 {
		return "", "", empty, errors.New("missing read-only model")
	}
	// Normalize product code separators only. Never route other devices to this family.
	normalized := strings.NewReplacer("-", "", "_", "", " ", "").Replace(model)
	var p modelProfile
	switch {
	case strings.HasPrefix(id, "sonoffmini1gsp-") && strings.Contains(normalized, "MINI1GSP"):
		p = modelProfile{"MINI-1GSP", 1, 1, .01}
	case strings.HasPrefix(id, "sonoffpro2gsp-") && strings.Contains(normalized, "PRO2GSP"):
		p = modelProfile{"PRO-2GSP", 2, 0, .001}
	case strings.HasPrefix(id, "sonoffpro4gsp-") && strings.Contains(normalized, "PRO4GSP"):
		if !c.Pro4Preview {
			return "", "", empty, errors.New("PRO-4GSP preview requires verified model family units/indexing and explicit opt-in")
		}
		// Manufacturer confirms PRO family 4 channels; RPC scaling compatibility is not yet independently documented for PRO-4GSP.
		p = modelProfile{"PRO-4GSP-preview", 4, 0, .001}
	default:
		return "", "", empty, errors.New("model/id family mismatch")
	}
	if info["initial_password"] != true || info["auth_en"] != true {
		return "", "", empty, &pollError{"authorized device password must be configured manually before connection", time.Minute}
	}
	if d, exists := info["auth_domain"]; exists && d != nil && d != id {
		return "", "", empty, &pollError{"auth domain identity mismatch", time.Minute}
	}
	return mac, id, p, nil
}
func setField(s *sample, key string, row map[string]any, field string, scale float64, required, nonnegative bool) {
	v, exists := row[field]
	if !exists && !required {
		return
	}
	n, ok := number(v)
	if !ok || (nonnegative && n < 0) {
		s.Err = errors.New("invalid or absent meter value")
		return
	}
	s.Values[key] = n * scale
}
func poll(ctx context.Context, c pollConfig, client *http.Client, now time.Time) ([]sample, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(c.TimeoutSeconds)*time.Second)
	defer cancel()
	info, e := rpc(ctx, c, client, "Sonoff.GetDeviceInfo", 0, 1, "", now)
	if e != nil {
		return nil, e
	}
	mac, id, p, e := identity(info, c)
	if e != nil {
		return nil, e
	}
	var rows []sample
	for i := 0; i < p.count; i++ {
		ch := i + p.offset
		sw, e := rpc(ctx, c, client, "Switch.GetStatus", ch, 2+i*2, id, now)
		if e != nil {
			return nil, e
		}
		meter, e := rpc(ctx, c, client, "Meter.GetStatus", ch, 3+i*2, id, now)
		if e != nil {
			return nil, e
		}
		s := sample{ID: fmt.Sprintf("%s/channel:%d", mac, i+1), Name: fmt.Sprintf("SONOFF %s channel %d", p.family, i+1), Values: map[string]any{}, Observed: now.UTC()}
		if on, ok := sw["on"].(bool); ok {
			if on {
				s.Values["output"] = float64(1)
			} else {
				s.Values["output"] = float64(0)
			}
		} else {
			s.Err = errors.New("invalid switch state")
		}
		setField(&s, "active_power", meter, "power", .01, true, false)
		setField(&s, "voltage", meter, "voltage", .01, true, true)
		setField(&s, "current", meter, "current", .01, true, true)
		setField(&s, "frequency", meter, "freq", .01, true, true)
		setField(&s, "energy_import", meter, "total_energy", p.energyScale, true, true)
		setField(&s, "energy_returned", meter, "total_supply", p.energyScale, true, true)
		setField(&s, "day_energy_import", meter, "day_energy", p.energyScale, false, true)
		setField(&s, "day_energy_returned", meter, "day_supply", p.energyScale, false, true)
		setField(&s, "month_energy_import", meter, "month_energy", p.energyScale, false, true)
		setField(&s, "month_energy_returned", meter, "month_supply", p.energyScale, false, true)
		rows = append(rows, s)
	}
	return rows, nil
}
