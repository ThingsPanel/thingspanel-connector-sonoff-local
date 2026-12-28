package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

const commandPrefix = "plugin/sonoff-local/devices/command/"

var topicPart = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

type controlAsset struct {
	Tenant   string `json:"tenant_id"`
	Number   string `json:"device_number"`
	Remote   string `json:"remote_id"`
	Endpoint string `json:"endpoint"`
}
type controlLease struct {
	number, tenant string
	ctx            context.Context
	cancel         context.CancelFunc
	subscribed     bool
}

func parseControlAssets(raw string) (map[string]controlAsset, error) {
	out := map[string]controlAsset{}
	if strings.TrimSpace(raw) == "" {
		return out, nil
	}
	if len(raw) > 65536 {
		return nil, errors.New("control assets size")
	}
	// Parse enclosing object strictly so duplicate IDs/fields are rejected.
	m, e := strictObject([]byte(raw))
	if e != nil || len(m) > 128 {
		return nil, errors.New("invalid control asset map")
	}
	physical := map[string]bool{}
	numbers := map[string]bool{}
	for id, v := range m {
		a := asMap(v)
		if len(a) != 4 || !topicPart.MatchString(id) {
			return nil, errors.New("invalid control asset")
		}
		c := controlAsset{Tenant: value(a, "tenant_id"), Number: value(a, "device_number"), Remote: value(a, "remote_id"), Endpoint: value(a, "endpoint")}
		u, e := url.Parse(c.Endpoint)
		if e != nil || !topicPart.MatchString(c.Tenant) || !topicPart.MatchString(c.Number) || !remotePattern.MatchString(c.Remote) || u.Hostname() == "" || net.ParseIP(u.Hostname()) == nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
			return nil, errors.New("control asset requires exact IP origin and binding")
		}
		key := c.Endpoint + "\x00" + c.Remote
		if physical[key] || numbers[c.Number] {
			return nil, errors.New("duplicate physical control target")
		}
		physical[key] = true
		numbers[c.Number] = true
		out[id] = c
	}
	return out, nil
}
func (b *binding) cancelControl() {
	if b.control.cancel != nil {
		b.control.cancel()
	}
	b.control = controlLease{}
}
func (h *handler) revokeControl() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, b := range h.bound {
		if b.control.ctx != nil {
			b.cancelControl()
			if b.client != nil {
				b.client.Disconnect(100)
				b.client = nil
			}
		}
	}
}
func (h *handler) entitled(id string, dev, cfg map[string]any, token string) (controlAsset, bool) {
	a, ok := h.controlAssets[id]
	if !ok {
		return a, false
	}
	p, e := parseConfig(cfg)
	return a, e == nil && token != "" && value(dev, "tenant_id") == a.Tenant && value(dev, "device_number") == a.Number && value(cfg, "remote_id") == a.Remote && p.Endpoint == a.Endpoint && cfg["control_enabled"] == true && dev["is_enabled"] == "enabled" && dev["activate_flag"] == "active" && value(cfg, "device_number") == deviceNumber(p, a.Remote)
}
func (h *handler) applyEntitlement(id string, dev, cfg map[string]any, token string) {
	a, ok := h.entitled(id, dev, cfg, token)
	h.mu.Lock()
	defer h.mu.Unlock()
	b := h.bound[id]
	if b == nil {
		return
	}
	if !ok || b.token != token || !sameConfig(b.raw, cfg) {
		if b.control.ctx != nil {
			b.cancelControl()
			if b.client != nil {
				b.client.Disconnect(100)
				b.client = nil
			}
		}
		return
	}
	if b.control.ctx != nil && b.control.number == a.Number && b.control.tenant == a.Tenant {
		return
	}
	b.cancelControl()
	if b.client != nil {
		b.client.Disconnect(100)
		b.client = nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	b.control = controlLease{number: a.Number, tenant: a.Tenant, ctx: ctx, cancel: cancel}
}
func (h *handler) subscribeControlLocked(id string, b *binding) error {
	if h.info.ServiceIdentifier != "sonoff-local" || h.platform == nil || b.control.ctx == nil || b.control.subscribed || b.client == nil || !b.client.IsConnected() {
		return nil
	}
	c := b.client
	gen := b.generation
	n := b.control.number
	prefix := commandPrefix + n + "/"
	filter := prefix + "+"
	t := c.Subscribe(filter, 1, func(got mqtt.Client, m mqtt.Message) {
		if got != c || m.Retained() || m.Duplicate() || len(m.Payload()) > 4096 || !strings.HasPrefix(m.Topic(), prefix) {
			return
		}
		msgID := strings.TrimPrefix(m.Topic(), prefix)
		if !topicPart.MatchString(msgID) {
			return
		}
		raw := append([]byte(nil), m.Payload()...)
		select {
		case h.controlSlots <- struct{}{}:
			go func() { defer func() { <-h.controlSlots }(); h.command(id, gen, c, n, msgID, raw) }()
		default:
		}
	})
	if !t.WaitTimeout(3*time.Second) || t.Error() != nil {
		return errors.New("command subscription failed")
	}
	// MQTT 3.1.1 denied SUBACK (0x80) may have nil Paho token Error().
	// Require exact granted QoS1 for the actual topic; retry on a later poll.
	st, ok := t.(*mqtt.SubscribeToken)
	if !ok || !grantedQoS1(st.Result(), filter) {
		return errors.New("scoped command subscription not granted")
	}
	b.control.subscribed = true
	return nil
}
func grantedQoS1(result map[string]byte, filter string) bool {
	qos, ok := result[filter]
	return ok && len(result) == 1 && qos == 1
}
func controlConfig(access, dev map[string]any) map[string]any {
	cfg := clone(parseMap(access["voucher"]))
	delete(cfg, "control_enabled")
	pr := parseMap(dev["protocol_config"])
	cfg["remote_id"] = pr["remote_id"]
	cfg["device_number"] = pr["device_number"]
	if pr["control_enabled"] == true {
		cfg["control_enabled"] = true
	}
	return cfg
}
func (h *handler) freshEntitlement(raw []byte, id, number, tenant, token string, cfg map[string]any) bool {
	// The SDK returns the data array. Decode all nested JSON objects strictly;
	// voucher and protocol_config may themselves be serialized JSON strings.
	wrapped := append(append([]byte(`{"data":`), raw...), '}')
	frame, e := strictObject(wrapped)
	access, ok := frame["data"].([]any)
	if e != nil || !ok {
		return false
	}
	parsed := func(v any) (map[string]any, bool) {
		if m, ok := v.(map[string]any); ok {
			return m, true
		}
		if str, ok := v.(string); ok {
			m, e := strictObject([]byte(str))
			return m, e == nil
		}
		return nil, false
	}
	expected, e := parseConfig(cfg)
	if e != nil {
		return false
	}
	hits := 0
	numberHits := 0
	physicalHits := 0
	valid := false
	for _, itemAccess := range access {
		a := asMap(itemAccess)
		if a == nil {
			return false
		}
		items, ok := a["devices"].([]any)
		if !ok {
			continue
		}
		av, ok := parsed(a["voucher"])
		if !ok {
			return false
		}
		for _, item := range items {
			d := asMap(item)
			if d == nil {
				return false
			}
			pr, ok := parsed(d["protocol_config"])
			if !ok {
				return false
			}
			dv, ok := parsed(d["voucher"])
			if !ok {
				return false
			}
			c := controlConfig(map[string]any{"voucher": av}, map[string]any{"protocol_config": pr})
			if value(d, "device_number") == number {
				numberHits++
			}
			if value(c, "remote_id") == value(cfg, "remote_id") {
				candidate, err := parseConfig(c)
				if err == nil && candidate.Endpoint == expected.Endpoint {
					physicalHits++
				}
			}
			if value(d, "id") != id {
				continue
			}
			hits++
			tok := value(dv, "username")
			asset, ok := h.entitled(id, d, c, tok)
			valid = ok && asset.Number == number && asset.Tenant == tenant && tok == token && sameConfig(c, cfg)
		}
	}
	return hits == 1 && numberHits == 1 && physicalHits == 1 && valid
}
func (h *handler) command(id string, gen uint64, c mqtt.Client, n, msgID string, payload []byte) {
	h.mu.Lock()
	b := h.bound[id]
	if b == nil || b.generation != gen || b.client != c || b.control.ctx == nil || !b.control.subscribed || b.control.number != n {
		h.mu.Unlock()
		return
	}
	now := time.Now()
	for k, t := range h.controlSeen {
		if now.Sub(t) > 24*time.Hour {
			delete(h.controlSeen, k)
		}
	}
	// The CE response topic carries only messageId. Dedup globally across devices.
	if _, ok := h.controlSeen[msgID]; ok || len(h.controlSeen) >= 4096 {
		h.mu.Unlock()
		return
	}
	h.controlSeen[msgID] = now
	if h.controlBusy[b.config.Endpoint] {
		h.mu.Unlock()
		return
	}
	origin := b.config.Endpoint
	h.controlBusy[origin] = true
	defer func() { h.mu.Lock(); delete(h.controlBusy, origin); h.mu.Unlock() }()
	parent := b.control.ctx
	tenant := b.control.tenant
	token := b.token
	cfg := clone(b.raw)
	pc := b.config
	remote := b.remoteID
	h.mu.Unlock()
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	authorized := func(ctx context.Context) bool {
		if ctx.Err() != nil {
			return false
		}
		h.mu.Lock()
		b := h.bound[id]
		same := b != nil && b.generation == gen && b.client == c && b.control.ctx == parent && b.control.subscribed && c.IsConnected()
		h.mu.Unlock()
		if !same {
			return false
		}
		raw, e := h.platform.ServiceAccessList(ctx)
		return e == nil && h.freshEntitlement(raw, id, n, tenant, token, cfg) && ctx.Err() == nil
	}
	if !authorized(ctx) {
		return
	}
	want, e := switchCommand(payload)
	result := 1
	if e == nil {
		st, e := h.stateFor(pc)
		if e == nil && st.mu.TryLock() {
			e = performRelayControl(ctx, pc, h.allowedCIDRs, remote, want, authorized)
			st.next = time.Time{}
			st.mu.Unlock()
			if e == nil {
				result = 0
			}
		}
	}
	if !authorized(ctx) {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	b = h.bound[id]
	if b == nil || b.generation != gen || b.client != c || b.control.ctx != parent || !c.IsConnected() {
		return
	}
	body, _ := json.Marshal(map[string]int{"result": result})
	t := c.Publish("devices/command/response/"+msgID, 1, false, body)
	_ = t.WaitTimeout(2 * time.Second)
}
