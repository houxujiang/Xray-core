package dispatcher

import (
	"testing"

	"github.com/xtls/xray-core/app/dns/fakedns"
	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/pipe"
	"github.com/xtls/xray-core/common/session"
)

func TestFakeDNSSniff(t *testing.T) {
	engine, err := fakedns.New(&fakedns.FakeDnsPoolMulti{Pools: []*fakedns.FakeDnsPool{{IpPool: "198.18.0.0/24", LruSize: 16}}})
	if err != nil {
		t.Fatal(err)
	}
	d := Dispatcher{fdns: engine}
	ip := engine.GetFakeIPForDomain("mapped.example", true, false)[0]
	ob := &session.Outbound{Target: net.UDPDestination(ip, 53)}
	ctx := session.ContextWithContent(session.ContextWithOutbounds(t.Context(), []*session.Outbound{ob}), &session.Content{})
	if _, err := NewSniffer(nil).SniffMetadata(ctx); err != common.ErrNoClue {
		t.Fatalf("disabled FakeDNS: %v", err)
	}
	domainSource, protocolSource, err := d.sniff(ctx, nil, true, net.Network_UDP)
	if err != nil || domainSource.Domain() != "mapped.example" || protocolSource.Protocol() != "fakedns" {
		t.Fatalf("metadata: %v, %v, %v", domainSource, protocolSource, err)
	}

	ob.Target = net.TCPDestination(ip, 80)
	for _, hit := range []bool{true, false} {
		if !hit {
			ob.Target.Address = net.ParseAddress("198.18.0.1")
			if ob.Target.Address == ip {
				ob.Target.Address = net.ParseAddress("198.18.0.2")
			}
		}
		reader, writer := pipe.New()
		if err := writer.WriteMultiBuffer(buf.MultiBuffer{buf.FromBytes([]byte("GET / HTTP/1.1\r\nHost: content.example\r\n\r\n"))}); err != nil {
			t.Fatal(err)
		}
		cached := &cachedReader{reader: reader}
		domainSource, protocolSource, err := d.sniff(ctx, cached, false, net.Network_TCP)
		cached.Interrupt()
		want := "content.example"
		if hit {
			want = "mapped.example"
		}
		if err != nil || domainSource.Domain() != want || protocolSource.Protocol() != "http1" {
			t.Fatalf("hit=%t: %v, %v, %v", hit, domainSource, protocolSource, err)
		}
		for _, override := range []string{"http", "fakedns"} {
			target := &session.Outbound{Target: ob.Target}
			request := session.SniffingRequest{OverrideDestinationForProtocol: []string{override}, RouteOnly: true}
			d.overrideDestination(ctx, domainSource, target, request)
			expected := ob.Target
			if !hit || override == "fakedns" {
				expected.Address = net.DomainAddress(want)
			}
			if target.Target != expected || target.RouteTarget.IsValid() {
				t.Fatalf("hit=%t override=%s: target=%v route=%v", hit, override, target.Target, target.RouteTarget)
			}
		}
	}
}

func TestSniffProtocolRetry(t *testing.T) {
	ctx := t.Context()
	s := NewSniffer(nil)
	if _, err := s.Sniff(ctx, []byte("GET"), net.Network_TCP); err != common.ErrNoClue {
		t.Fatalf("partial header: %v", err)
	}
	result, err := s.Sniff(ctx, []byte("GET / HTTP/1.1\r\nHost: example.org\r\n\r\n"), net.Network_TCP)
	if err != nil || result.Domain() != "example.org" {
		t.Fatalf("HTTP retry: %v, %v", result, err)
	}
	packet := make([]byte, 20)
	packet[0] = 0x41
	result, err = s.Sniff(ctx, packet, net.Network_UDP)
	if err != nil || result.Protocol() != "bittorrent" {
		t.Fatalf("uTP: %v, %v", result, err)
	}
}
