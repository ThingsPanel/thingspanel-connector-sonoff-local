package t197reference

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

const src = "sonoffpro3pct-001122334455"
const dst = "reference-fixture"

func referenceFrame(t *testing.T) map[string]any {
	t.Helper()
	phase := func(v, c, p, pf int) map[string]any {
		return map[string]any{"voltage": v, "current": c, "apparent_power": 500, "active_power": p, "power_factor": pf, "freq": 4998}
	}
	pair := func(f, r int) map[string]any { return map[string]any{"forward": f, "reverse": r} }
	return map[string]any{"id": 7, "src": src, "dst": dst, "result": map[string]any{
		"metrics": map[string]any{"total_power": -82, "today_energy": pair(11, 9), "month_energy": pair(222, 33), "total_energy": pair(12345, 678),
			"phase_a": phase(23012, 0, -22, -100), "phase_b": phase(23123, 112, 0, 0), "phase_c": phase(22999, 202, -60, 99)},
		"error": map[string]any{"error1": false, "error2": false, "error3": false, "error4": false},
	}}
}
func bytesFor(t *testing.T, v any) []byte {
	t.Helper()
	raw, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	return raw
}
func TestReferenceUnitsAndSemantics(t *testing.T) {
	got, e := Decode(bytesFor(t, referenceFrame(t)), src, dst, 7)
	if e != nil {
		t.Fatal(e)
	}
	want := map[string]float64{
		"total_active_power_w":    -82,
		"today_energy_forward_wh": 11, "today_energy_reverse_wh": 9, "month_energy_forward_wh": 222, "month_energy_reverse_wh": 33,
		"total_energy_forward_wh": 12345, "total_energy_reverse_wh": 678,
		"phase_a_voltage_v": 230.12, "phase_a_current_a": 0, "phase_a_apparent_power_va": 500, "phase_a_active_power_w": -22, "phase_a_power_factor": -1, "phase_a_frequency_hz": 49.98,
		"phase_b_voltage_v": 231.23, "phase_b_current_a": 1.12, "phase_b_apparent_power_va": 500, "phase_b_active_power_w": 0, "phase_b_power_factor": 0, "phase_b_frequency_hz": 49.98,
		"phase_c_voltage_v": 229.99, "phase_c_current_a": 2.02, "phase_c_apparent_power_va": 500, "phase_c_active_power_w": -60, "phase_c_power_factor": .99, "phase_c_frequency_hz": 49.98,
	}
	if len(got) != len(want) {
		t.Fatalf("fields %d != %d", len(got), len(want))
	}
	for k, v := range want {
		if n, ok := got[k]; !ok || math.Abs(n-v) > 1e-8 {
			t.Fatalf("%s=%v want %v", k, n, v)
		}
	}
	for k := range got {
		if strings.Contains(k, "output") || strings.Contains(k, "relay") || strings.Contains(k, "import") || strings.Contains(k, "export") {
			t.Fatal("inferred or unsupported field", k)
		}
	}
}
func TestRejectBadReferenceFrames(t *testing.T) {
	result := func(f map[string]any) map[string]any { return f["result"].(map[string]any) }
	metrics := func(f map[string]any) map[string]any { return result(f)["metrics"].(map[string]any) }
	phase := func(f map[string]any) map[string]any { return metrics(f)["phase_a"].(map[string]any) }
	cases := map[string]func(map[string]any){
		"wrong request":            func(f map[string]any) { f["id"] = 8 },
		"legacy family":            func(f map[string]any) { f["src"] = "sonoffmini1gsp-001122334455" },
		"wrong destination":        func(f map[string]any) { f["dst"] = "other" },
		"rpc error":                func(f map[string]any) { f["error"] = map[string]any{"code": 401} },
		"component id":             func(f map[string]any) { result(f)["id"] = 0 },
		"missing metrics":          func(f map[string]any) { delete(result(f), "metrics") },
		"missing error":            func(f map[string]any) { delete(result(f), "error") },
		"alarm true":               func(f map[string]any) { result(f)["error"].(map[string]any)["error2"] = true },
		"missing phase":            func(f map[string]any) { delete(metrics(f), "phase_c") },
		"missing reading":          func(f map[string]any) { delete(phase(f), "freq") },
		"numeric string":           func(f map[string]any) { phase(f)["voltage"] = "23000" },
		"negative voltage":         func(f map[string]any) { phase(f)["voltage"] = -1 },
		"bad PF":                   func(f map[string]any) { phase(f)["power_factor"] = 101 },
		"null reading":             func(f map[string]any) { phase(f)["active_power"] = nil },
		"missing energy direction": func(f map[string]any) { delete(metrics(f)["total_energy"].(map[string]any), "reverse") },
		"negative energy":          func(f map[string]any) { metrics(f)["total_energy"].(map[string]any)["forward"] = -1 },
	}
	for k, mut := range cases {
		t.Run(k, func(t *testing.T) {
			f := referenceFrame(t)
			mut(f)
			if got, e := Decode(bytesFor(t, f), src, dst, 7); e == nil || got != nil {
				t.Fatalf("bad frame accepted: %s", k)
			}
		})
	}
	good := bytesFor(t, referenceFrame(t))
	for _, raw := range [][]byte{append(append([]byte{}, good...), []byte("{}")...), []byte("{}"), make([]byte, (256<<10)+1)} {
		if got, e := Decode(raw, src, dst, 7); e == nil || got != nil {
			t.Fatal("invalid wire accepted")
		}
	}
}
