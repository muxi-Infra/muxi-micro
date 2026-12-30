package nacos

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/nacos-group/nacos-sdk-go/v2/vo"
)

// Run against a disposable, authenticated local Nacos instance with an existing
// test namespace. The test owns only a unique group/dataId and removes it afterwards.
func TestNacosConfigIntegration(t *testing.T) {
	addr := os.Getenv("NACOS_TEST_ADDR")
	if addr == "" {
		t.Skip("set NACOS_TEST_ADDR and NACOS_TEST_{NAMESPACE,USERNAME,PASSWORD} for local integration")
	}
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		t.Fatal("NACOS_TEST_ADDR must be a numeric loopback address")
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || port == 0 {
		t.Fatal("invalid local port")
	}
	namespace, username, password := os.Getenv("NACOS_TEST_NAMESPACE"), os.Getenv("NACOS_TEST_USERNAME"), os.Getenv("NACOS_TEST_PASSWORD")
	if namespace == "" || username == "" || password == "" {
		t.Fatal("test namespace and credentials are required")
	}
	client, err := NewNacosClient(namespace, username, password, t.TempDir(), 5000, []ClientAddr{{Ip: host, Port: port}})
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseClient()

	param := vo.ConfigParam{
		Group:   "muxi-micro-sdk-test",
		DataId:  fmt.Sprintf("migration-%d.yaml", time.Now().UnixNano()),
		Content: "value: initial",
	}
	publish := func() {
		t.Helper()
		ok, err := client.PublishConfig(param)
		if err != nil || !ok {
			t.Fatalf("publish test config: ok=%t err=%v", ok, err)
		}
	}
	defer func() {
		if ok, err := client.DeleteConfig(param); err != nil || !ok {
			t.Errorf("delete test config: ok=%t err=%v", ok, err)
		}
	}()
	publish()
	// Publishing acknowledges persistence before the server cache necessarily sees it.
	for deadline := time.Now().Add(10 * time.Second); ; {
		got, err := client.GetConfig(param)
		if err == nil && got == param.Content {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("published config not yet readable: err=%v", err)
		}
		time.Sleep(100 * time.Millisecond)
	}

	for _, missing := range []vo.ConfigParam{
		{Group: param.Group, DataId: param.DataId + "-missing"},
		{Group: param.Group + "-missing", DataId: param.DataId},
	} {
		if got, err := client.GetConfig(missing); err == nil && got != "" {
			t.Fatal("missing config returned unexpected content")
		}
	}
	public, err := NewNacosClient("", username, password, t.TempDir(), 5000, []ClientAddr{{Ip: host, Port: port}})
	if err != nil {
		t.Fatal(err)
	}
	defer public.CloseClient()
	if got, err := public.GetConfig(param); err == nil && got != "" {
		t.Fatal("config unexpectedly visible in the public namespace")
	}

	type cfg struct {
		Value string `yaml:"value"`
	}
	manager, err := LoadNacosConfig[cfg](client, param.Group, param.DataId)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := manager.Close(); err != nil {
			t.Errorf("cancel listener: %v", err)
		}
	}()
	if got := manager.GetData().Value; got != "initial" {
		t.Fatalf("initial config value = %q", got)
	}

	updates := manager.WatchData()
	param.Content = "value: updated"
	publish()
	timeout := time.After(30 * time.Second)
	for {
		select {
		case <-updates:
			if manager.GetData().Value == "updated" {
				return
			}
		case <-timeout:
			t.Fatal("configuration watch did not deliver updated value")
		}
	}
}
