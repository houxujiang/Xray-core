package dns

import (
	"github.com/xtls/xray-core/common/net"
)

type FakeDNSEngine interface {
	GetFakeIPForDomain(domain string) []net.Address
	GetFakeIPForDomain3(domain string, ipv4, ipv6 bool) []net.Address
	GetDomainFromFakeDNS(ip net.Address) string
	IsIPInIPPool(ip net.Address) bool
}

var (
	FakeIPv4Pool = "198.18.0.0/15"
	FakeIPv6Pool = "2001:2::/48"
)
