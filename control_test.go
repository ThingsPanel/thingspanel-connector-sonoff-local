package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ThingsPanel/thingspanel-connector-sonoff-local/internal/fixture"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/eclipse/paho.mqtt.golang/packets"
	sdk "github.com/thingspanel/device-connector-sdk-go"
)

// A synthetic independently verified digest/RPC device, never a true hardware probe.
type relayMock struct {
	model                                         string
	mu                                            sync.Mutex
	state                                         map[int]bool
	writes, readbacks, unauthWrites, wrongChannel int
	fault                                         string
}

var digestPair = regexp.MustCompile(`([a-z]+)=(?:"([^"]*)"|([^,\s]+))`)

func fixtureAuth(h, realm string) bool {
	p := map[string]string{}
	for _, m := range digestPair.FindAllStringSubmatch(h, -1) {
		v := m[2]
		if v == "" {
			v = m[3]
		}
		p[m[1]] = v
	}
	return p["realm"] == realm && p["username"] == "admin" && p["algorithm"] == "SHA-256" && p["nonce"] == "controlNonce" && p["uri"] == "/rpc" && p["qop"] == "auth" && p["nc"] == "00000001" && p["cnonce"] != "" && p["response"] == hash(hash("admin:"+realm+":"+fixture.Password)+":controlNonce:00000001:"+p["cnonce"]+":auth:"+hash("POST:/rpc"))
}
func (d *relayMock) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var m map[string]any
	if r.Method != "POST" || r.URL.Path != "/rpc" || json.NewDecoder(r.Body).Decode(&m) != nil {
		w.WriteHeader(400)
		return
	}
	realm := "sonoff" + strings.ToLower(strings.ReplaceAll(d.model, "-", "")) + "-" + fixture.MAC
	method := stringv(m["method"])
	params := asMap(m["params"])
	if method != "Sonoff.GetDeviceInfo" || d.model != "MINI-1GSP" {
		if !fixtureAuth(r.Header.Get("Authorization"), realm) {
			if method == "Switch.Set" {
				d.unauthWrites++
			}
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Digest realm="%s", nonce="controlNonce", algorithm=SHA-256, qop="auth"`, realm))
			w.WriteHeader(401)
			return
		}
	}
	frame := map[string]any{"id": m["id"], "src": realm, "dst": m["src"]}
	if method == "Sonoff.GetDeviceInfo" {
		frame["result"] = map[string]any{"id": realm, "mac": fixture.MAC, "model": "SN-ESP32-" + d.model + "-01", "auth_en": true, "initial_password": true, "auth_domain": realm}
		json.NewEncoder(w).Encode(frame)
		return
	}
	n, ok := number(params["id"])
	ch := int(n)
	if !ok || n != float64(ch) || (d.model == "MINI-1GSP" && ch != 1) || (d.model == "PRO-2GSP" && (ch < 0 || ch > 1)) {
		d.wrongChannel++
		w.WriteHeader(400)
		return
	}
	if d.state == nil {
		d.state = map[int]bool{}
	}
	switch method {
	case "Switch.GetStatus":
		if d.writes > 0 {
			d.readbacks++
		}
		state := d.state[ch]
		if d.fault == "readback" && d.writes > 0 {
			state = !state
		}
		frame["result"] = map[string]any{"id": ch, "on": state}
	case "Switch.Set":
		value, ok := params["on"].(bool)
		if !ok || len(params) != 2 {
			w.WriteHeader(400)
			return
		}
		d.writes++
		if d.fault == "http" {
			w.WriteHeader(500)
			return
		}
		if d.fault == "rpc" {
			frame["error"] = map[string]any{"code": -1}
			break
		}
		d.state[ch] = value
		if d.fault == "wrongack" {
			frame["id"] = 999
		}
		if d.fault == "duplicate" {
			fmt.Fprintf(w, `{"id":%v,"src":%q,"dst":"thingspanel","result":{},"result":{}}`, m["id"], realm)
			return
		}
		frame["result"] = map[string]any{}
	default:
		w.WriteHeader(405)
		return
	}
	json.NewEncoder(w).Encode(frame)
}
func (d *relayMock) counts() (int, int, int, int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.writes, d.readbacks, d.unauthWrites, d.wrongChannel
}
func TestRelayControlModelsAndReadback(t *testing.T) {
	a, _ := parseAllowCIDRs("127.0.0.1/32")
	for _, tc := range []struct {
		model, remote, fault string
		allow, ok            bool
		writes               int
	}{
		{"MINI-1GSP", "channel:1", "", true, true, 1}, {"PRO-2GSP", "channel:1", "", true, true, 1}, {"PRO-2GSP", "channel:2", "", true, true, 1},
		{"MINI-1GSP", "channel:2", "", true, false, 0}, {"PRO-4GSP", "channel:1", "", true, false, 0},
		{"MINI-1GSP", "channel:1", "", false, false, 0}, {"MINI-1GSP", "channel:1", "readback", true, false, 1},
		{"MINI-1GSP", "channel:1", "rpc", true, false, 1}, {"MINI-1GSP", "channel:1", "http", true, false, 1}, {"MINI-1GSP", "channel:1", "wrongack", true, false, 1}, {"MINI-1GSP", "channel:1", "duplicate", true, false, 1},
	} {
		t.Run(fmt.Sprint(tc), func(t *testing.T) {
			f := &relayMock{model: tc.model, fault: tc.fault}
			s := httptest.NewServer(f)
			defer s.Close()
			c := conf(t, s.URL)
			c.Pro4Preview = true
			e := performRelayControl(context.Background(), c, a, fixture.MAC+"/"+tc.remote, true, func(context.Context) bool { return tc.allow })
			w, r, u, ch := f.counts()
			if (e == nil) != tc.ok || w != tc.writes || u != 0 || ch != 0 || (tc.ok && r < 1) {
				t.Fatalf("e=%v writes=%d readback=%d unauth=%d wrongChan=%d", e, w, r, u, ch)
			}
		})
	}
}
func TestCommandStrict(t *testing.T) {
	for _, v := range []string{`{"method":"set_power","params":{"value":true},"method":"set_power"}`, `{"method":"set_power","params":{"value":true,"value":false}}`, `{"method":"set_power","params":{"value":"true"}}`, `{"method":"toggle","params":{"value":true}}`, `{"method":"set_power","params":{"value":true,"id":0}}`, `{"method":"set_power","params":{"value":true}}{}`, `{"method":"set_power","params":null}`, `{"method":"set_power","params":{"value":false},"device_number":"other"}`} {
		if _, e := switchCommand([]byte(v)); e == nil {
			t.Fatal("bad command accepted")
		}
	}
	if got, e := switchCommand([]byte(`{"method":"set_power","params":{"value":false}}`)); e != nil || got {
		t.Fatal("false command lost")
	}
}
func TestFreshEntitlementAndLease(t *testing.T) {
	h := newHandler(sdk.ConnectorInfo{})
	v := voucher("http://127.0.0.1:12345")
	remote := fixture.MAC + "/channel:1"
	c, _ := parseConfig(v)
	p := map[string]any{"remote_id": remote, "device_number": deviceNumber(c, remote), "control_enabled": true}
	d := map[string]any{"id": "binding", "tenant_id": "tenant1", "device_number": "svc-actual", "is_enabled": "enabled", "activate_flag": "active", "protocol_config": p, "voucher": map[string]any{"username": "dev-token"}}
	a := map[string]any{"voucher": v, "devices": []any{d}}
	h.controlAssets = map[string]controlAsset{"binding": {"tenant1", "svc-actual", remote, c.Endpoint}}
	cfg := controlConfig(a, d)
	verify := func(a ...map[string]any) bool {
		raw, _ := json.Marshal(a)
		return h.freshEntitlement(raw, "binding", "svc-actual", "tenant1", "dev-token", cfg)
	}
	if !verify(a) {
		t.Fatal("auth row denied")
	}
	for _, k := range []string{"tenant_id", "device_number", "is_enabled", "activate_flag", "voucher"} {
		old := d[k]
		d[k] = "wrong"
		if verify(a) {
			t.Fatal("forged entitlement", k)
		}
		d[k] = old
	}
	p["control_enabled"] = false
	if verify(a) {
		t.Fatal("revoked opt-in")
	}
	p["control_enabled"] = true
	if verify(a, a) {
		t.Fatal("duplicate row")
	}
	if verify(map[string]any{"voucher": v}) {
		t.Fatal("missing binding")
	}
	if e := h.OnDeviceAdd(context.Background(), sdk.DeviceAddRequest{DeviceID: "binding", AccessToken: "dev-token", DeviceConfig: cfg}); e != nil {
		t.Fatal(e)
	}
	h.applyEntitlement("binding", d, cfg, "dev-token")
	lease := h.bound["binding"].control.ctx
	if lease == nil {
		t.Fatal("lease missing")
	}
	h.OnDeviceDelete(context.Background(), sdk.DeviceDeleteRequest{DeviceID: "binding"})
	if lease.Err() == nil {
		t.Fatal("lease not cancelled")
	}
}
func TestScopedMQTTEndToEnd(t *testing.T) {
	bin, e := exec.LookPath("mosquitto")
	if e != nil {
		t.Skip("mosquitto unavailable")
	}
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	addr := l.Addr().String()
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	confpath := filepath.Join(t.TempDir(), "broker.conf")
	os.WriteFile(confpath, []byte(fmt.Sprintf("listener %d 127.0.0.1\nallow_anonymous true\npersistence false\n", port)), 0600)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-c", confpath)
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() { cancel(); cmd.Wait() }()
	deadline := time.Now().Add(4 * time.Second)
	for {
		c, e := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if e == nil {
			c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("broker start")
		}
		time.Sleep(25 * time.Millisecond)
	}
	d := &relayMock{model: "MINI-1GSP"}
	s := httptest.NewServer(d)
	defer s.Close()
	// Mock only authenticated stock platform access-list; broker test verifies wire topic/result, not actual stock ACL.
	v := voucher(s.URL)
	remote := fixture.MAC + "/channel:1"
	c, _ := parseConfig(v)
	row := map[string]any{"id": "bind1", "tenant_id": "tenant1", "device_number": "svc-real", "activate_flag": "active", "is_enabled": "enabled", "voucher": map[string]any{"username": "device-token"}, "protocol_config": map[string]any{"remote_id": remote, "device_number": deviceNumber(c, remote), "control_enabled": true}}
	access := map[string]any{"voucher": v, "devices": []any{row}}
	var revoked atomic.Bool
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if r.Method != "POST" || r.URL.Path != "/api/v1/plugin/service/access/list" || r.Header.Get("Authorization") != "Bearer runtime-test" || body["service_identifier"] != "sonoff-local" {
			w.WriteHeader(403)
			return
		}
		if revoked.Load() {
			json.NewEncoder(w).Encode(map[string]any{"data": []any{}})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"data": []any{access}})
	}))
	defer upstream.Close()
	info := sdk.ConnectorInfo{ServiceIdentifier: "sonoff-local", MQTTBroker: "tcp://" + addr, BackendURL: upstream.URL, RuntimeToken: "runtime-test"}
	h := newHandler(info)
	defer h.clearBindings()
	h.platform = sdk.NewPlatformClient(info, nil)
	h.controlAssets = map[string]controlAsset{"bind1": {"tenant1", "svc-real", remote, c.Endpoint}}
	if e = reconcileOnce(ctx, h.platform, h); e != nil {
		t.Fatal(e)
	}
	ce := mqtt.NewClient(mqtt.NewClientOptions().AddBroker(info.MQTTBroker).SetClientID("ce-synthetic-command").SetCleanSession(true).SetAutoReconnect(false))
	tok := ce.Connect()
	if !tok.WaitTimeout(3*time.Second) || tok.Error() != nil {
		t.Fatal("ce connect")
	}
	defer ce.Disconnect(100)
	replies := make(chan string, 20)
	tok = ce.Subscribe("devices/command/response/+", 1, func(_ mqtt.Client, m mqtt.Message) { replies <- m.Topic() + " " + string(m.Payload()) })
	if !tok.WaitTimeout(3*time.Second) || tok.Error() != nil {
		t.Fatal("reply subscribe")
	}
	send := func(num, msg, payload string, retained bool) {
		t.Helper()
		tok := ce.Publish(commandPrefix+num+"/"+msg, 1, retained, payload)
		if !tok.WaitTimeout(2*time.Second) || tok.Error() != nil {
			t.Fatal("send failed")
		}
	}
	expect := func(msg, body string) {
		t.Helper()
		select {
		case got := <-replies:
			if got != "devices/command/response/"+msg+" "+body {
				t.Fatalf("wrong reply %s", got)
			}
		case <-time.After(4 * time.Second):
			t.Fatal("missing reply")
		}
	}
	body := `{"method":"set_power","params":{"value":true}}`
	// Persist a retained command before the connector subscribes. A retained
	// delivery on initial subscription must be dropped.
	send("svc-real", "retained", body, true)
	h.mu.Lock()
	b := h.bound["bind1"]
	e = h.publishLocked("bind1", b, nil, false)
	subbed := b.control.subscribed
	h.mu.Unlock()
	if e != nil || !subbed {
		t.Fatalf("subscribe unavailable %v", e)
	}
	time.Sleep(150 * time.Millisecond)
	w, _, _, _ := d.counts()
	if w != 0 {
		t.Fatal("retained replay executed")
	}
	send("svc-fake", "wrong", body, false)
	send("svc-real", "unknown", `{"method":"toggle","params":{"value":true}}`, false)
	expect("unknown", `{"result":1}`)
	send("svc-real", "good", body, false)
	expect("good", `{"result":0}`)
	send("svc-real", "good", body, false)
	time.Sleep(200 * time.Millisecond)
	w, r, u, _ := d.counts()
	if w != 1 || r < 1 || u != 0 || calls.Load() < 4 {
		t.Fatalf("wire failure writes=%d readbacks=%d auth=%d", w, r, calls.Load())
	}
	send("svc-real", "off", `{"method":"set_power","params":{"value":false}}`, false)
	expect("off", `{"result":0}`)
	revoked.Store(true)
	send("svc-real", "revoked", body, false)
	time.Sleep(350 * time.Millisecond)
	w, _, _, _ = d.counts()
	if w != 2 {
		t.Fatal("revoked command mutated")
	}
	select {
	case v := <-replies:
		t.Fatalf("unexpected response %s", v)
	default:
	}
}

func TestGrantedQoS1(t *testing.T) {
	f := commandPrefix + "svc-real/+"
	for _, q := range []byte{0, 2, 0x80} {
		if grantedQoS1(map[string]byte{f: q}, f) {
			t.Fatal("invalid SUBACK accepted")
		}
	}
	if grantedQoS1(map[string]byte{"wrong": 1}, f) || grantedQoS1(map[string]byte{f: 1, "other": 1}, f) {
		t.Fatal("wrong subscription accepted")
	}
	if !grantedQoS1(map[string]byte{f: 1}, f) {
		t.Fatal("valid QoS1 denied")
	}
}

func TestStockFixtureLabMutationAndSeparateObserver(t *testing.T) {
	for _, tc := range []struct {
		model, remote string
		channel       int
		initial       bool
	}{
		{"MINI-1GSP", "channel:1", 1, true}, {"PRO-2GSP", "channel:1", 0, true}, {"PRO-2GSP", "channel:2", 1, false},
	} {
		t.Run(tc.model+tc.remote, func(t *testing.T) {
			f := &fixture.Device{Model: tc.model, ControlLab: true}
			s := httptest.NewServer(f)
			defer s.Close()
			pc := conf(t, s.URL)
			allowed, _ := parseAllowCIDRs("127.0.0.1/32")
			observe := func() (bool, int) {
				r, e := http.Get(s.URL + "/__lab/control-observation")
				if e != nil {
					t.Fatal(e)
				}
				defer r.Body.Close()
				var m map[string]struct {
					Output bool
					Writes int
				}
				if r.StatusCode != 200 || json.NewDecoder(r.Body).Decode(&m) != nil {
					t.Fatal("observer failed")
				}
				v, ok := m[fmt.Sprint(tc.channel)]
				if !ok {
					t.Fatal("missing channel")
				}
				return v.Output, v.Writes
			}
			initial, w := observe()
			if initial != tc.initial || w != 0 {
				t.Fatal("unexpected initial fixture")
			}
			if e := performRelayControl(context.Background(), pc, allowed, fixture.MAC+"/"+tc.remote, !initial, func(context.Context) bool { return true }); e != nil {
				t.Fatal(e)
			}
			got, w := observe()
			if got == initial || w != 1 {
				t.Fatal("actual harness independent state failure")
			}
			rows, e := poll(context.Background(), pc, client(pc), time.Now())
			if e != nil {
				t.Fatal(e)
			}
			want := float64(0)
			if got {
				want = 1
			}
			if v := findSample(t, rows, tc.remote).Values["output"]; v != want {
				t.Fatal("poll did not independently read observed switch")
			}
		})
	}
	f := &fixture.Device{Model: "MINI-1GSP"}
	s := httptest.NewServer(f)
	defer s.Close()
	r, e := http.Get(s.URL + "/__lab/control-observation")
	if e != nil {
		t.Fatal(e)
	}
	defer r.Body.Close()
	if r.StatusCode != 404 {
		t.Fatal("observer enabled without flag")
	}
}

// The broker emits MQTT 3.1.1 SUBACK denial with nil library Error(), then
// grants QoS1 after its simulated scope refresh. No command topic is sent.
func TestRealPahoDeniedSubAckRetry(t *testing.T) {
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	serverDone := make(chan error, 1)
	go func() {
		c, e := l.Accept()
		if e != nil {
			serverDone <- e
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		p, e := packets.ReadPacket(c)
		if e != nil {
			serverDone <- e
			return
		}
		if _, ok := p.(*packets.ConnectPacket); !ok {
			serverDone <- fmt.Errorf("not Connect")
			return
		}
		a := packets.NewControlPacket(packets.Connack).(*packets.ConnackPacket)
		if e = a.Write(c); e != nil {
			serverDone <- e
			return
		}
		for _, q := range []byte{0x80, 1} {
			p, e = packets.ReadPacket(c)
			if e != nil {
				serverDone <- e
				return
			}
			sub, ok := p.(*packets.SubscribePacket)
			if !ok || len(sub.Topics) != 1 || sub.Topics[0] != commandPrefix+"svc-real/+" {
				serverDone <- fmt.Errorf("unexpected subscription")
				return
			}
			ack := packets.NewControlPacket(packets.Suback).(*packets.SubackPacket)
			ack.MessageID = sub.MessageID
			ack.ReturnCodes = []byte{q}
			if e = ack.Write(c); e != nil {
				serverDone <- e
				return
			}
		}
		// Let the client observe granted state before closing connection.
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		_, _ = packets.ReadPacket(c)
		serverDone <- nil
	}()
	c := mqtt.NewClient(mqtt.NewClientOptions().AddBroker("tcp://" + l.Addr().String()).SetClientID("tp819-suback-denial-test").SetCleanSession(true).SetAutoReconnect(false))
	tok := c.Connect()
	if !tok.WaitTimeout(3*time.Second) || tok.Error() != nil {
		t.Fatal("connect test")
	}
	h := newHandler(sdk.ConnectorInfo{ServiceIdentifier: "sonoff-local"})
	h.platform = sdk.NewPlatformClient(h.info, nil)
	leaseCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b := &binding{client: c, control: controlLease{number: "svc-real", ctx: leaseCtx}}
	if e := h.subscribeControlLocked("binding", b); e == nil || b.control.subscribed {
		t.Fatal("denied SUBACK falsely subscribed")
	}
	if e := h.subscribeControlLocked("binding", b); e != nil || !b.control.subscribed {
		t.Fatalf("later QoS1 grant not accepted: %v", e)
	}
	c.Disconnect(100)
	select {
	case e := <-serverDone:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("mock broker did not exit")
	}
}
