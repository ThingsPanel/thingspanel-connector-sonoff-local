package main

import (
	"fmt"
	"github.com/ThingsPanel/thingspanel-connector-sonoff-local/internal/fixture"
	"log"
	"net/http"
	"os"
)

func main() {
	host := os.Getenv("MOCK_HOST")
	if host == "" {
		host = "127.0.0.1"
	}
	lab := os.Getenv("MOCK_CONTROL_LAB") == "1"
	for i, m := range []string{"MINI-1GSP", "PRO-2GSP", "PRO-4GSP"} {
		addr := fmt.Sprintf("%s:%d", host, 18081+i)
		d := &fixture.Device{Model: m, ControlLab: lab && m != "PRO-4GSP"}
		go func() { log.Fatal(http.ListenAndServe(addr, d)) }()
	}
	if lab {
		// Separate, real controllable simulator but intentionally unauthorized CE binding.
		d := &fixture.Device{Model: "PRO-2GSP", MACAddress: "aabbccddee11", ControlLab: true}
		go func() { log.Fatal(http.ListenAndServe(fmt.Sprintf("%s:18084", host), d)) }()
	}
	select {}
}
