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
	for i, m := range []string{"MINI-1GSP", "PRO-2GSP", "PRO-4GSP"} {
		addr := fmt.Sprintf("%s:%d", host, 18081+i)
		go func() { log.Fatal(http.ListenAndServe(addr, &fixture.Device{Model: m})) }()
	}
	select {}
}
