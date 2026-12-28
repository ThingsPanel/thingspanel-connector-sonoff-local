// SPDX-License-Identifier: Apache-2.0
// Package t197reference is a synthetic, unconnected reference decoder.
// It is NOT a device identity check, network client, or supported plugin capability.
package t197reference

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"regexp"
)

var sourcePattern = regexp.MustCompile("^sonoffpro3pct-[0-9a-f]{12}$")

// Decode accepts an already supplied response frame for the documented
// PRO-3PCT120 EnergyMeter.GetStatus method. The source prefix is documented
// in the method example but does NOT authenticate a device or prove its
// GetDeviceInfo model. No network, credentials, configuration or control.
func Decode(raw []byte, expectedSource, expectedDestination string, requestID int) (map[string]float64, error) {
	if len(raw) > 256<<10 || !sourcePattern.MatchString(expectedSource) || expectedDestination == "" || requestID < 1 {
		return nil, errors.New("invalid reference frame parameters")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var frame map[string]any
	if dec.Decode(&frame) != nil || frame == nil || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("invalid response frame")
	}
	id, ok := numeric(frame["id"])
	if !ok || id != float64(requestID) || frame["src"] != expectedSource || frame["dst"] != expectedDestination {
		return nil, errors.New("response correlation mismatch")
	}
	if _, exists := frame["error"]; exists {
		return nil, errors.New("RPC error")
	}
	result, _ := frame["result"].(map[string]any)
	// The documented result has metrics/error, NOT a component id.
	if _, exists := result["id"]; exists {
		return nil, errors.New("unexpected component identity")
	}
	metrics, _ := result["metrics"].(map[string]any)
	flags, _ := result["error"].(map[string]any)
	if metrics == nil || flags == nil {
		return nil, errors.New("missing metrics or error status")
	}
	// Conservative reference behavior: no partial telemetry or alarm inference.
	for _, k := range []string{"error1", "error2", "error3", "error4"} {
		flag, ok := flags[k].(bool)
		if !ok || flag {
			return nil, errors.New("invalid or abnormal phase status")
		}
	}
	fields := make(map[string]float64)
	add := func(dst string, src map[string]any, key string, scale, min, max float64) bool {
		n, ok := numeric(src[key])
		if !ok || n < min || n > max {
			return false
		}
		fields[dst] = n * scale
		return true
	}
	if !add("total_active_power_w", metrics, "total_power", 1, -math.MaxFloat64, math.MaxFloat64) {
		return nil, errors.New("invalid total power")
	}
	for _, k := range []string{"today_energy", "month_energy", "total_energy"} {
		pair, _ := metrics[k].(map[string]any)
		// Forward/reverse follows device metering direction, not inferred grid import/export.
		for _, direction := range []string{"forward", "reverse"} {
			if !add(k+"_"+direction+"_wh", pair, direction, 1, 0, math.MaxFloat64) {
				return nil, errors.New("invalid energy pair")
			}
		}
	}
	for _, phase := range []string{"phase_a", "phase_b", "phase_c"} {
		row, _ := metrics[phase].(map[string]any)
		for _, m := range []struct {
			source, name    string
			scale, min, max float64
		}{
			{"voltage", "voltage_v", .01, 0, math.MaxFloat64},
			{"current", "current_a", .01, 0, math.MaxFloat64},
			{"apparent_power", "apparent_power_va", 1, 0, math.MaxFloat64},
			{"active_power", "active_power_w", 1, -math.MaxFloat64, math.MaxFloat64},
			{"power_factor", "power_factor", .01, -100, 100},
			{"freq", "frequency_hz", .01, 0, math.MaxFloat64},
		} {
			if !add(phase+"_"+m.name, row, m.source, m.scale, m.min, m.max) {
				return nil, errors.New("invalid phase measurement")
			}
		}
	}
	return fields, nil
}

func numeric(v any) (float64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	f, err := n.Float64()
	return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
}
