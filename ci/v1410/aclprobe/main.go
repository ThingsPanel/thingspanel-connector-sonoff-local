// Disposable runner probe; fixed loopback lab broker, no vendor traffic or publish.
package main

import (
	"encoding/json"
	"fmt"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	"os"
	"regexp"
	"time"
)

type fixture struct {
	Username string
	Password string
	Own      string
	Other    string
	Mode     string
}

func require(ok bool, label string) {
	if !ok {
		fmt.Println("FAIL_GATE ACL " + label)
		os.Exit(1)
	}
}
func main() {
	var f fixture
	require(json.NewDecoder(os.Stdin).Decode(&f) == nil, "fixture")
	re := regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	require(f.Username != "" && len(f.Username) <= 2048 && re.MatchString(f.Own) && re.MatchString(f.Other) && f.Own != f.Other && (f.Mode == "normal" || f.Mode == "revoked"), "scope")
	c := mqtt.NewClient(mqtt.NewClientOptions().AddBroker("tcp://127.0.0.1:58148").SetClientID(fmt.Sprintf("tp819-p051-acl-%d", time.Now().UnixNano())).SetUsername(f.Username).SetPassword(f.Password).SetCleanSession(true).SetAutoReconnect(false).SetConnectTimeout(5 * time.Second))
	t := c.Connect()
	require(t.WaitTimeout(7*time.Second), "CONNACK")
	if t.Error() != nil {
		require(f.Mode == "revoked", "credential denied unexpectedly")
		fmt.Println("PASS ACL revoked credential denied")
		return
	}
	defer c.Disconnect(100)
	const root = "plugin/sonoff-local/devices/command/"
	qos := func(filter string) byte {
		t := c.Subscribe(filter, 1, func(_ mqtt.Client, _ mqtt.Message) {})
		require(t.WaitTimeout(5*time.Second) && t.Error() == nil, "SUBACK")
		st, ok := t.(*mqtt.SubscribeToken)
		require(ok, "SUBACK type")
		result := st.Result()
		q, ok := result[filter]
		require(ok && len(result) == 1, "SUBACK exact filter")
		return q
	}
	if f.Mode == "revoked" {
		require(qos(root+f.Own+"/+") == 0x80, "revoked command scope denied")
		fmt.Println("PASS ACL revoked command scope denied")
		return
	}
	require(qos(root+f.Own+"/+") == 1, "own QoS1")
	require(qos(root+f.Other+"/+") == 0x80, "other denied")
	require(qos(root+"+/+") == 0x80, "wildcard denied")
	fmt.Println("PASS ACL own command scope granted and foreign/wildcard denied")
}
