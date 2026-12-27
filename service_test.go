package main

import (
	"context"
	"encoding/json"
	"github.com/ThingsPanel/thingspanel-connector-sonoff-local/internal/fixture"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func voucher(u string) map[string]any {
	return map[string]any{"base_url": u, "username": "admin", "password": fixture.Password, "interval_seconds": 10, "timeout_seconds": 4}
}
func conf(t *testing.T, u string) pollConfig {
	t.Helper()
	c, e := parseConfig(voucher(u))
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func client(c pollConfig) *http.Client {
	a, _ := parseAllowCIDRs("127.0.0.1/32")
	return makeHTTPClient(c, a...)
}
func findSample(t *testing.T, rows []sample, component string) sample {
	t.Helper()
	for _, r := range rows {
		if r.ID == fixture.MAC+"/"+component {
			return r
		}
	}
	t.Fatal("component not found", component)
	return sample{}
}
func TestModelSpecificRPCIndicesAndUnits(t *testing.T) {
	cases := []struct {
		model   string
		n       int
		energy  float64
		preview bool
	}{{"MINI-1GSP", 1, 123.45, false}, {"PRO-2GSP", 2, 12.345, false}, {"PRO-4GSP", 4, 12.345, true}}
	for _, tt := range cases {
		t.Run(tt.model, func(t *testing.T) {
			fixtureDevice := &fixture.Device{Model: tt.model}
			srv := httptest.NewServer(fixtureDevice)
			defer srv.Close()
			c := conf(t, srv.URL)
			c.Pro4Preview = tt.preview
			got, e := poll(context.Background(), c, client(c), time.Now())
			if e != nil || len(got) != tt.n {
				t.Fatal("profile poll", len(got), e)
			}
			for i, s := range got {
				if s.Err != nil {
					t.Fatal(s.Err)
				}
				if s.ID != fixture.MAC+"/channel:"+strconv.Itoa(i+1) {
					t.Fatal("logical identity")
				}
				v, ok := s.Values["energy_import"].(float64)
				want := tt.energy * float64(i+1)
				if !ok || math.Abs(v-want) > 1e-8 {
					t.Fatal("energy", v, want)
				}
				if i == 0 && s.Values["active_power"] != float64(0) {
					t.Fatal("true zero lost")
				}
				if i > 0 && s.Values["active_power"] != float64(-320*(i+1)) {
					t.Fatal("sign or scale lost")
				}
				if s.Values["voltage"] != 230.5 || s.Values["current"] != 1.2 || s.Values["frequency"] != float64(50) {
					t.Fatal("scale mismatch", s.Values)
				}
			}
			if fixtureDevice.Mismatches.Load() != 0 {
				t.Fatal("wrong wire index/method")
			}
		})
	}
}
func TestPro4PreviewAndNoPasswordWrites(t *testing.T) {
	d := &fixture.Device{Model: "PRO-4GSP"}
	srv := httptest.NewServer(d)
	defer srv.Close()
	c := conf(t, srv.URL)
	if _, e := poll(context.Background(), c, client(c), time.Now()); e == nil || d.StatusCalls.Load() != 0 {
		t.Fatal("unverified PRO4 profile enabled by default")
	}
	d2 := &fixture.Device{Model: "MINI-1GSP"}
	d2.Fault.Store(1)
	other := httptest.NewServer(d2)
	defer other.Close()
	c = conf(t, other.URL)
	if _, e := poll(context.Background(), c, client(c), time.Now()); e == nil || d2.StatusCalls.Load() != 0 || d2.Mismatches.Load() != 0 {
		t.Fatal("unconfigured device did not fail closed")
	}
	noPass := voucher(other.URL)
	delete(noPass, "password")
	if _, e := parseConfig(noPass); e == nil {
		t.Fatal("missing password accepted")
	}
}
func TestDigestStrictAndFaults(t *testing.T) {
	realm := "sonoffmini1gsp-" + fixture.MAC
	for _, challenge := range []string{"Basic realm=x", `Digest qop="auth", realm="wrong", nonce="x", algorithm=SHA-256`, `Digest qop="auth", realm="` + realm + `", nonce="x", algorithm=MD5`, `Digest qop="auth-int", realm="` + realm + `", nonce="x", algorithm=SHA-256`} {
		if _, e := digestHeader(challenge, realm, "/rpc", fixture.Password); e == nil {
			t.Fatal("unsafe auth challenge accepted")
		}
	}
	f := &fixture.Device{Model: "MINI-1GSP"}
	srv := httptest.NewServer(f)
	defer srv.Close()
	c := conf(t, srv.URL)
	s, e := poll(context.Background(), c, client(c), time.Now())
	if e != nil || len(s) != 1 || f.Calls.Load() != 5 {
		t.Fatal("digest challenge flow", s, e)
	}
	bad := c
	bad.Password = "incorrect"
	if _, e := poll(context.Background(), bad, client(bad), time.Now()); e == nil {
		t.Fatal("incorrect password accepted")
	}
	for _, fault := range []int64{2, 3, 4, 5, 7} {
		f.Fault.Store(fault)
		if _, e := poll(context.Background(), c, client(c), time.Now()); e == nil {
			t.Fatal("RPC fault accepted", fault)
		}
	}
	f.Fault.Store(6)
	s, e = poll(context.Background(), c, client(c), time.Now())
	if e != nil || s[0].Err == nil {
		t.Fatal("null power online")
	}
	f.Fault.Store(0)
	s, e = poll(context.Background(), c, client(c), time.Now())
	if e != nil || s[0].Err != nil {
		t.Fatal("good recovery")
	}
}
func discover(t *testing.T, h *handler, v map[string]any, component string) sdk.DiscoveredDevice {
	t.Helper()
	res, e := h.ListDevices(context.Background(), sdk.DeviceListRequest{Voucher: marshal(v), Page: 1, PageSize: 100})
	if e != nil {
		t.Fatal(e)
	}
	for _, d := range res.List {
		if strings.Contains(d.ProtocolConfig, fixture.MAC+"/"+component) {
			return d
		}
	}
	t.Fatal("no requested component", component)
	return sdk.DiscoveredDevice{}
}
func bindingCfg(t *testing.T, v map[string]any, d sdk.DiscoveredDevice) map[string]any {
	t.Helper()
	var m map[string]any
	_ = json.Unmarshal([]byte(d.ProtocolConfig), &m)
	if len(m) != 2 || m["device_number"] != d.DeviceNumber || strings.Contains(d.ProtocolConfig, fixture.Password) {
		t.Fatal("identity or credential leak", m)
	}
	c := clone(v)
	for k, x := range m {
		c[k] = x
	}
	return c
}
func TestBindingLifecycle(t *testing.T) {
	f := &fixture.Device{Model: "MINI-1GSP"}
	srv := httptest.NewServer(f)
	defer srv.Close()
	h := newHandler(sdk.ConnectorInfo{})
	defer h.clearBindings()
	v := voucher(srv.URL)
	d := discover(t, h, v, "channel:1")
	c := bindingCfg(t, v, d)
	ctx := context.Background()
	if d2 := discover(t, h, v, "channel:1"); d2.DeviceNumber != d.DeviceNumber || f.Calls.Load() != 5 {
		t.Fatal("cache or identity issue")
	}
	if e := h.OnDeviceAdd(ctx, sdk.DeviceAddRequest{DeviceID: "platform-one", AccessToken: "fake", DeviceConfig: c}); e != nil {
		t.Fatal(e)
	}
	var statuses []bool
	var tokens []string
	h.publishOverride = func(id, tok string, m map[string]any, online bool) error {
		if id != "platform-one" {
			t.Fatal("wrong platform id")
		}
		if online && m["active_power"] != float64(0) {
			t.Fatal("zero lost")
		}
		statuses = append(statuses, online)
		tokens = append(tokens, tok)
		return nil
	}
	h.runJob(ctx, h.jobs()[0])
	h.runJob(ctx, h.jobs()[0])
	if len(statuses) != 1 || !statuses[0] {
		t.Fatal(statuses)
	}
	stale := h.jobs()[0]
	if e := h.OnDeviceAdd(ctx, sdk.DeviceAddRequest{DeviceID: "platform-one", AccessToken: "rotated", DeviceConfig: c}); e != nil {
		t.Fatal(e)
	}
	h.runJob(ctx, stale)
	if len(tokens) != 1 {
		t.Fatal("stale generation")
	}
	h.runJob(ctx, h.jobs()[0])
	if tokens[1] != "rotated" {
		t.Fatal(tokens)
	}
	st, _ := h.stateFor(conf(t, srv.URL))
	st.mu.Lock()
	st.next = time.Time{}
	st.mu.Unlock()
	f.Fault.Store(6)
	h.runJob(ctx, h.jobs()[0])
	if statuses[2] {
		t.Fatal("fault online")
	}
	f.Fault.Store(0)
	st.mu.Lock()
	st.next = time.Time{}
	st.mu.Unlock()
	h.runJob(ctx, h.jobs()[0])
	if !statuses[3] {
		t.Fatal("no recovery")
	}
	_ = h.OnDeviceDelete(ctx, sdk.DeviceDeleteRequest{DeviceID: "platform-one"})
	if len(h.jobs()) != 0 {
		t.Fatal("unbind failed")
	}
	bad := clone(c)
	bad["device_number"] = "svc-assigned"
	if h.OnDeviceAdd(ctx, sdk.DeviceAddRequest{DeviceID: "bad", AccessToken: "fake", DeviceConfig: bad}) == nil {
		t.Fatal("invalid platform identity accepted")
	}
}
func TestSDKReadOnlyAndReconcile(t *testing.T) {
	f := &fixture.Device{Model: "MINI-1GSP"}
	srv := httptest.NewServer(f)
	defer srv.Close()
	var access any
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/v1/plugin/service/access/list" || r.Header.Get("Authorization") != "Bearer fake-runtime" {
			w.WriteHeader(403)
			return
		}
		j := []any{}
		if access != nil {
			j = append(j, access)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": j})
	}))
	defer backend.Close()
	info := sdk.ConnectorInfo{ServiceIdentifier: "sonoff-local", InstanceID: "test", BackendURL: backend.URL, RuntimeToken: "fake-runtime"}
	h := newHandler(info)
	defer h.clearBindings()
	server := sdk.NewServer(info, h)
	httpSrv := httptest.NewServer(server)
	defer httpSrv.Close()
	for p, needle := range map[string]string{"/health": "ok", "/api/v1/form/config": "base_url", "/api/v1/form/config?form_type=CFG": "device_number", "/api/v1/plugin/device/list?voucher=" + url.QueryEscape(marshal(voucher(srv.URL))) + "&page=1&page_size=10": "device_number"} {
		r, e := http.Get(httpSrv.URL + p)
		if e != nil {
			t.Fatal(e)
		}
		var obj any
		_ = json.NewDecoder(r.Body).Decode(&obj)
		r.Body.Close()
		s := marshal(obj)
		if r.StatusCode != 200 || !strings.Contains(s, needle) || strings.Contains(s, fixture.Password) {
			t.Fatal("invalid sdk route", p)
		}
	}
	r, e := http.Post(httpSrv.URL+"/api/v1/device/command", "application/json", strings.NewReader(`{"device_id":"id","command":{"set":1}}`))
	if e != nil {
		t.Fatal(e)
	}
	r.Body.Close()
	if r.StatusCode >= 200 && r.StatusCode < 300 {
		t.Fatal("read-only command accepted")
	}
	v := voucher(srv.URL)
	d := discover(t, h, v, "channel:1")
	access = map[string]any{"voucher": marshal(v), "devices": []any{map[string]any{"id": "platform-one", "device_number": "svc-assigned", "protocol_config": d.ProtocolConfig, "voucher": marshal(map[string]any{"username": "fake"})}}}
	if e := reconcileOnce(context.Background(), server.Platform(), h); e != nil {
		t.Fatal(e)
	}
	cfg, tok := h.snapshot()
	if cfg["platform-one"]["device_number"] != d.DeviceNumber || tok["platform-one"] != "fake" {
		t.Fatal("reconcile identity wrong")
	}
	access = nil
	if e := reconcileOnce(context.Background(), server.Platform(), h); e != nil || len(h.jobs()) != 0 {
		t.Fatal("reconcile deletion", e)
	}
}
func TestEgressRateCredentialIsolation(t *testing.T) {
	for _, u := range []string{"http://x:bad@localhost", "http://localhost/status", "http://localhost?token=x", "http://169.254.169.254", "file:///tmp/a"} {
		if _, e := parseConfig(voucher(u)); e == nil {
			t.Fatal("bad url", u)
		}
	}
	if _, e := parseAllowCIDRs("0.0.0.0/0"); e == nil {
		t.Fatal("allow-all")
	}
	f := &fixture.Device{Model: "MINI-1GSP"}
	srv := httptest.NewServer(f)
	defer srv.Close()
	c := conf(t, srv.URL)
	a, _ := parseAllowCIDRs("192.0.2.10/32")
	if _, e := poll(context.Background(), c, makeHTTPClient(c, a...), time.Now()); e == nil {
		t.Fatal("egress boundary failed")
	}
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, srv.URL, 302) }))
	defer redirect.Close()
	rconf := conf(t, redirect.URL)
	if _, e := poll(context.Background(), rconf, client(rconf), time.Now()); e == nil || f.Calls.Load() != 0 {
		t.Fatal("redirect followed")
	}
	h := newHandler(sdk.ConnectorInfo{})
	st, _ := h.stateFor(c)
	f.Fault.Store(5)
	_, _, e := st.samplesDue(context.Background(), c)
	if e == nil || time.Until(st.next) < 19*time.Second {
		t.Fatal("retry after")
	}
	_, _, _ = st.samplesDue(context.Background(), c)
	if f.Calls.Load() != 3 {
		t.Fatal("rate limit not cached")
	}
	c.Password = "different"
	different, _ := h.stateFor(c)
	if st == different {
		t.Fatal("secret cache shared")
	}
}
