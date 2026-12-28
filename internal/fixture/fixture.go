// Synthetic OpenEdge RPC fixture. Control is restricted to explicit lab mode; no actual device captures.
package fixture

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
)

const Password = "lab-sonoff-password"
const MAC = "aabbccddeeff"
const Nonce = "fixtureSonoffNonce"

type Device struct {
	Model       string
	MACAddress  string
	ControlLab  bool
	mu          sync.Mutex
	output      map[int]bool
	writes      map[int]int
	Fault       atomic.Int64
	Calls       atomic.Int64
	StatusCalls atomic.Int64
	Mismatches  atomic.Int64
}

func hash(s string) string { a := sha256.Sum256([]byte(s)); return hex.EncodeToString(a[:]) }

var param = regexp.MustCompile(`([a-z]+)=(?:"([^"]*)"|([^,\s]+))`)

func digestValid(header, realm string) bool {
	if !strings.HasPrefix(header, "Digest ") {
		return false
	}
	p := map[string]string{}
	for _, m := range param.FindAllStringSubmatch(header, -1) {
		v := m[2]
		if v == "" {
			v = m[3]
		}
		p[m[1]] = v
	}
	expect := hash(hash("admin:"+realm+":"+Password) + ":" + Nonce + ":00000001:" + p["cnonce"] + ":auth:" + hash("POST:/rpc"))
	return p["realm"] == realm && p["username"] == "admin" && p["uri"] == "/rpc" && p["qop"] == "auth" && p["nonce"] == Nonce && p["response"] == expect && p["nc"] == "00000001" && p["algorithm"] == "SHA-256" && p["cnonce"] != ""
}

type request struct {
	ID     int            `json:"id"`
	Src    string         `json:"src"`
	Method string         `json:"method"`
	Params map[string]any `json:"params"`
}

func (d *Device) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if r.URL.Path == "/__lab/control-observation" {
		ip, _, _ := net.SplitHostPort(r.RemoteAddr)
		if !d.ControlLab || r.Method != "GET" || net.ParseIP(ip) == nil || !net.ParseIP(ip).IsLoopback() {
			w.WriteHeader(404)
			return
		}
		observations := map[string]map[string]any{}
		count, offset := 2, 0
		if d.Model == "MINI-1GSP" {
			count, offset = 1, 1
		}
		for i := 0; i < count; i++ {
			ch := i + offset
			on := i%2 == 0
			if v, ok := d.output[ch]; ok {
				on = v
			}
			observations[fmt.Sprint(ch)] = map[string]any{"output": on, "writes": d.writes[ch]}
		}
		_ = json.NewEncoder(w).Encode(observations)
		return
	}
	d.Calls.Add(1)
	if r.Method != http.MethodPost || r.URL.Path != "/rpc" || r.URL.RawQuery != "" {
		d.Mismatches.Add(1)
		w.WriteHeader(405)
		return
	}
	var req request
	if json.NewDecoder(r.Body).Decode(&req) != nil || req.ID == 0 || req.Src == "" {
		w.WriteHeader(400)
		return
	}
	if req.Method != "Sonoff.GetDeviceInfo" && req.Method != "Switch.GetStatus" && req.Method != "Meter.GetStatus" && !(d.ControlLab && req.Method == "Switch.Set" && (d.Model == "MINI-1GSP" || d.Model == "PRO-2GSP")) {
		d.Mismatches.Add(1)
		w.WriteHeader(405)
		return
	}
	family := strings.ReplaceAll(strings.ToLower(d.Model), "-", "")
	mac := d.MACAddress
	if mac == "" {
		mac = MAC
	}
	identity := "sonoff" + family + "-" + mac
	mini := d.Model == "MINI-1GSP"
	count := 1
	offset := 1
	if !mini {
		offset = 0
		count = 2
		if d.Model == "PRO-4GSP" {
			count = 4
		}
	}
	// MINI allows unauthenticated device info. PRO firmware requires transport auth even for device info.
	if !(mini && req.Method == "Sonoff.GetDeviceInfo") && !digestValid(r.Header.Get("Authorization"), identity) {
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Digest qop="auth", realm="%s", nonce="%s", algorithm=SHA-256`, identity, Nonce))
		w.WriteHeader(401)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	frame := map[string]any{"src": identity, "dst": req.Src, "id": req.ID}
	fault := d.Fault.Load()
	if req.Method == "Sonoff.GetDeviceInfo" {
		frame["result"] = map[string]any{"name": d.Model, "model": "SN-ESP32-" + d.Model + "-01", "id": identity, "mac": mac, "auth_en": fault != 1, "auth_domain": identity, "initial_password": fault != 1}
	} else {
		d.StatusCalls.Add(1)
		ch, ok := req.Params["id"].(float64)
		if !ok || ch < float64(offset) || ch >= float64(offset+count) {
			d.Mismatches.Add(1)
			frame["error"] = map[string]any{"code": -32602, "message": "invalid channel"}
			_ = json.NewEncoder(w).Encode(frame)
			return
		}
		logical := int(ch) - offset + 1
		if fault == 2 {
			frame["error"] = map[string]any{"code": -32000, "message": "fixture RPC failure"}
			_ = json.NewEncoder(w).Encode(frame)
			return
		}
		if fault == 3 {
			frame["id"] = req.ID + 1
		}
		if fault == 4 {
			frame["src"] = "sonoffmini1gsp-000000000001"
		}
		if fault == 5 {
			w.Header().Set("Retry-After", "20")
			w.WriteHeader(429)
			return
		}
		if req.Method == "Switch.GetStatus" {
			on := logical%2 == 1
			if v, ok := d.output[int(ch)]; ok && d.ControlLab {
				on = v
			}
			frame["result"] = map[string]any{"id": ch, "on": on}
		} else if req.Method == "Switch.Set" && d.ControlLab {
			on, ok := req.Params["on"].(bool)
			if !ok || len(req.Params) != 2 {
				frame["error"] = map[string]any{"code": -32602}
				_ = json.NewEncoder(w).Encode(frame)
				return
			}
			if d.output == nil {
				d.output = map[int]bool{}
				d.writes = map[int]int{}
			}
			d.output[int(ch)] = on
			d.writes[int(ch)]++
			frame["result"] = map[string]any{}
		} else {
			v := map[string]any{"id": ch, "power": -32000 * logical, "voltage": 23050, "current": 120, "freq": 5000, "total_energy": 12345 * logical, "total_supply": 1500 * logical}
			if logical == 1 {
				v["power"] = 0
			}
			if fault == 6 {
				v["power"] = nil
			}
			if fault == 7 {
				v["id"] = ch + 1
			}
			frame["result"] = v
		}
	}
	_ = json.NewEncoder(w).Encode(frame)
}
