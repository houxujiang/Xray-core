package core_test

import (
	"testing"

	"github.com/xtls/xray-core/app/dispatcher"
	appdns "github.com/xtls/xray-core/app/dns"
	"github.com/xtls/xray-core/app/dns/fakedns"
	"github.com/xtls/xray-core/app/dns/localdns"
	"github.com/xtls/xray-core/app/proxyman"
	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/protocol"
	"github.com/xtls/xray-core/common/serial"
	"github.com/xtls/xray-core/common/uuid"
	. "github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/proxy/dokodemo"
	"github.com/xtls/xray-core/proxy/vmess"
	"github.com/xtls/xray-core/proxy/vmess/outbound"
	"github.com/xtls/xray-core/testing/servers/tcp"
	"google.golang.org/protobuf/proto"
)

func TestFakeDNSConfig(t *testing.T) {
	v4 := &fakedns.FakeDnsPool{IpPool: fakedns.FakeIPv4Pool, LruSize: 256}
	v6 := &fakedns.FakeDnsPool{IpPool: fakedns.FakeIPv6Pool, LruSize: 256}
	single := serial.ToTypedMessage(v4)
	multi := serial.ToTypedMessage(&fakedns.FakeDnsPoolMulti{Pools: []*fakedns.FakeDnsPool{v4, v6}})
	for i, cfg := range []*serial.TypedMessage{single, multi} {
		instance, err := New(&Config{App: []*serial.TypedMessage{cfg}})
		if err != nil {
			t.Fatal(err)
		}
		if err := instance.Start(); err != nil {
			t.Fatal(err)
		}
		ips := instance.FakeDNS.GetFakeIPForDomain("example.org", true, true)
		if len(ips) != i+1 || !ips[0].Family().IsIPv4() || (i == 1 && !ips[1].Family().IsIPv6()) {
			t.Fatalf("invalid mapping: %v", ips)
		}
		for _, ip := range ips {
			if instance.FakeDNS.GetDomainFromFakeDNS(ip) != "example.org" {
				t.Fatalf("missing mapping for %v", ip)
			}
		}
		common.Must(instance.Close())
	}
	for _, apps := range [][]*serial.TypedMessage{{single, multi}, {multi, single}, {single, single}, {multi, multi}} {
		if _, err := New(&Config{App: apps}); err == nil {
			t.Fatal("accepted duplicate FakeDNS configuration")
		}
	}
}

func TestXrayDefaultDNS(t *testing.T) {
	instance, err := New(&Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = instance.Close() })
	if _, ok := instance.DNS.(*localdns.Client); !ok {
		t.Fatalf("default DNS client = %T", instance.DNS)
	}
}

func TestXrayEmptyDNSWithoutDispatcher(t *testing.T) {
	instance, err := New(&Config{
		App: []*serial.TypedMessage{
			serial.ToTypedMessage(&appdns.Config{}),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = instance.Close() })
	if _, ok := instance.DNS.(*appdns.DNS); !ok {
		t.Fatalf("configured DNS client = %T", instance.DNS)
	}
}

func TestXrayClose(t *testing.T) {
	port := tcp.PickPort()

	userID := uuid.New()
	config := &Config{
		App: []*serial.TypedMessage{
			serial.ToTypedMessage(&dispatcher.Config{}),
			serial.ToTypedMessage(&proxyman.InboundConfig{}),
			serial.ToTypedMessage(&proxyman.OutboundConfig{}),
		},
		Inbound: []*InboundHandlerConfig{
			{
				ReceiverSettings: serial.ToTypedMessage(&proxyman.ReceiverConfig{
					PortList: &net.PortList{
						Range: []*net.PortRange{net.SinglePortRange(port)},
					},
					Listen: net.NewIPOrDomain(net.LocalHostIP),
				}),
				ProxySettings: serial.ToTypedMessage(&dokodemo.Config{
					RewriteAddress:  net.NewIPOrDomain(net.LocalHostIP),
					RewritePort:     uint32(0),
					AllowedNetworks: []net.Network{net.Network_TCP},
				}),
			},
		},
		Outbound: []*OutboundHandlerConfig{
			{
				ProxySettings: serial.ToTypedMessage(&outbound.Config{
					Receiver: &protocol.ServerEndpoint{
						Address: net.NewIPOrDomain(net.LocalHostIP),
						Port:    uint32(0),
						User: &protocol.User{
							Account: serial.ToTypedMessage(&vmess.Account{
								Id: userID.String(),
							}),
						},
					},
				}),
			},
		},
	}

	cfgBytes, err := proto.Marshal(config)
	common.Must(err)

	server, err := StartInstance("protobuf", cfgBytes)
	common.Must(err)
	server.Close()
}
