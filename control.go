package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Decode all nested objects strictly: duplicate keys, trailing data, and non-object
// frames must not be accepted on the command or confirmation path.
func strictObject(raw []byte) (map[string]any, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var read func(int) (any, error)
	read = func(depth int) (any, error) {
		if depth > 16 {
			return nil, errors.New("JSON depth")
		}
		t, e := d.Token()
		if e != nil {
			return nil, e
		}
		switch t {
		case json.Delim('{'):
			m := map[string]any{}
			for d.More() {
				k, e := d.Token()
				if e != nil {
					return nil, e
				}
				s, ok := k.(string)
				if !ok {
					return nil, errors.New("JSON key")
				}
				if _, yes := m[s]; yes {
					return nil, errors.New("duplicate field")
				}
				v, e := read(depth + 1)
				if e != nil {
					return nil, e
				}
				m[s] = v
			}
			t, e = d.Token()
			if e != nil || t != json.Delim('}') {
				return nil, errors.New("object end")
			}
			return m, nil
		case json.Delim('['):
			var a []any
			for d.More() {
				v, e := read(depth + 1)
				if e != nil {
					return nil, e
				}
				a = append(a, v)
			}
			t, e = d.Token()
			if e != nil || t != json.Delim(']') {
				return nil, errors.New("array end")
			}
			return a, nil
		default:
			return t, nil
		}
	}
	x, e := read(0)
	m, ok := x.(map[string]any)
	if e != nil || !ok {
		return nil, errors.New("invalid object")
	}
	if _, e = d.Token(); e != io.EOF {
		return nil, errors.New("trailing JSON")
	}
	return m, nil
}
func switchCommand(raw []byte) (bool, error) {
	if len(raw) > 4096 {
		return false, errors.New("command size")
	}
	m, e := strictObject(raw)
	if e != nil || len(m) != 2 || m["method"] != "set_power" {
		return false, errors.New("unsupported command")
	}
	p := asMap(m["params"])
	want, ok := p["value"].(bool)
	if !ok || len(p) != 1 {
		return false, errors.New("boolean value only")
	}
	return want, nil
}

// SONOFF official OpenEdge Switch.Set (MINI id 1; PRO id 0 or 1).
// A mutation is NEVER sent as the digest challenge and NEVER retried.
func setRelayOnce(ctx context.Context, c pollConfig, client *http.Client, realm string, ch, requestID int, want bool, authorize func(context.Context) bool) error {
	if ctx.Err() != nil || !deviceIDPattern.MatchString(realm) || ch < 0 || ch > 1 {
		return errors.New("invalid relay target")
	}
	mk := func(method string, id int, params map[string]any, auth string) (*http.Request, error) {
		data, e := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "src": rpcSrc, "method": method, "params": params})
		if e != nil {
			return nil, e
		}
		req, e := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint+"/rpc", bytes.NewReader(data))
		if e != nil {
			return nil, e
		}
		// Do not allow Transport replay of a mutation: GetBody nil and fresh connection.
		req.GetBody = nil
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		return req, nil
	}
	challenge, e := mk("Switch.GetStatus", requestID-1, map[string]any{"id": ch}, "")
	if e != nil {
		return e
	}
	resp, e := client.Do(challenge)
	if e != nil {
		return errors.New("challenge unavailable")
	}
	header := resp.Header.Get("WWW-Authenticate")
	status := resp.StatusCode
	resp.Body.Close()
	if status != 401 {
		return errors.New("protected digest challenge required")
	}
	auth, e := digestHeader(header, realm, "/rpc", c.Password)
	if e != nil {
		return e
	}
	req, e := mk("Switch.Set", requestID, map[string]any{"id": ch, "on": want}, auth)
	if e != nil {
		return e
	}
	if authorize == nil || !authorize(ctx) || ctx.Err() != nil {
		return errors.New("authorization revoked")
	}
	resp, e = client.Do(req)
	if e != nil {
		return errors.New("mutation outcome unknown; no retry")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return errors.New("mutation rejected; no retry")
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if e != nil || len(b) > 65536 {
		return errors.New("invalid acknowledgement")
	}
	frame, e := strictObject(b)
	if e != nil {
		return e
	}
	rid, ok := number(frame["id"])
	result := asMap(frame["result"])
	// Official successful Switch.Set reply contains an empty result {}.
	if !ok || rid != float64(requestID) || frame["src"] != realm || frame["dst"] != rpcSrc || result == nil || len(result) != 0 {
		return errors.New("invalid mutation acknowledgement")
	}
	if _, exists := frame["error"]; exists {
		return errors.New("mutation RPC error")
	}
	return nil
}
func performRelayControl(ctx context.Context, c pollConfig, networks []*net.IPNet, remote string, want bool, authorize func(context.Context) bool) error {
	u, e := url.Parse(c.Endpoint)
	if e != nil || net.ParseIP(u.Hostname()) == nil || c.Password == "" || !remotePattern.MatchString(remote) {
		return errors.New("fixed authorized IP and bound relay required")
	}
	if !destinationAllowed(net.ParseIP(u.Hostname()), networks) {
		return errors.New("control endpoint denied")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(c.TimeoutSeconds)*time.Second)
	defer cancel()
	hc := makeHTTPClient(c, networks...)
	hc.Transport.(*http.Transport).DisableKeepAlives = true
	defer hc.CloseIdleConnections()
	now := time.Now()
	info, e := rpc(ctx, c, hc, "Sonoff.GetDeviceInfo", 0, 101, "", now)
	if e != nil {
		return e
	}
	mac, realm, p, e := identity(info, c)
	if e != nil {
		return e
	}
	if p.family != "MINI-1GSP" && p.family != "PRO-2GSP" {
		return errors.New("model not allowed for control")
	}
	if !strings.HasPrefix(remote, mac+"/channel:") {
		return errors.New("bound identity mismatch")
	}
	n, e := strconv.Atoi(strings.TrimPrefix(remote, mac+"/channel:"))
	if e != nil || n < 1 || n > p.count {
		return errors.New("bound channel mismatch")
	}
	ch := n - 1 + p.offset
	status, e := rpc(ctx, c, hc, "Switch.GetStatus", ch, 102, realm, time.Now())
	if e != nil {
		return e
	}
	if _, ok := status["on"].(bool); !ok {
		return errors.New("invalid pre-control state")
	}
	if e = setRelayOnce(ctx, c, hc, realm, ch, 104, want, authorize); e != nil {
		return e
	}
	// Fresh separate status, not value echoed by the command. Confirm same device
	// and component identity; cancellation means outcome unknown, never success.
	after, e := rpc(ctx, c, hc, "Switch.GetStatus", ch, 105, realm, time.Now())
	if e != nil {
		return e
	}
	got, ok := after["on"].(bool)
	if !ok || got != want || ctx.Err() != nil {
		return fmt.Errorf("independent relay state not confirmed")
	}
	return nil
}
