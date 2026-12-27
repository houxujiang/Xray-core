package fakedns

import (
	"math"
	"sync"
	"time"

	"github.com/xtls/xray-core/common/cache"
	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/common/net"
)

const (
	FakeIPv4Pool = "198.18.0.0/15"
	FakeIPv6Pool = "2001:2::/48"
)

// Engine allocates one address per matching pool, in configuration order.
type Engine struct {
	pools []*pool
}

type pool struct {
	network  *net.IPNet
	mappings cache.Lru
	mu       sync.Mutex
}

func New(config *FakeDnsPoolMulti) (*Engine, error) {
	if len(config.GetPools()) == 0 {
		return nil, errors.New("no FakeDNS pools configured")
	}
	e := &Engine{pools: make([]*pool, 0, len(config.Pools))}
	for i, c := range config.Pools {
		if c == nil || c.LruSize <= 0 || c.LruSize > math.MaxInt {
			return nil, errors.New("invalid FakeDNS pool size at index ", i)
		}
		_, network, err := net.ParseCIDR(c.IpPool)
		if err != nil {
			return nil, errors.New("invalid FakeDNS pool ", c.IpPool).Base(err)
		}
		ones, bits := network.Mask.Size()
		// Leave at least one address available for allocation before LRU eviction.
		if bits-ones < 63 && c.LruSize >= int64(1)<<(bits-ones) {
			return nil, errors.New("LRU size must be smaller than subnet size for ", c.IpPool)
		}
		// Reverse lookup must identify a single pool for every address.
		for j, p := range e.pools {
			if p.network.Contains(network.IP) || network.Contains(p.network.IP) {
				return nil, errors.New("overlapping FakeDNS pools: ", config.Pools[j].IpPool, " and ", c.IpPool)
			}
		}
		e.pools = append(e.pools, &pool{network: network, mappings: cache.NewLru(int(c.LruSize))})
	}
	return e, nil
}

func (e *Engine) IsIPInIPPool(ip net.Address) bool {
	if !ip.Family().IsIP() {
		return false
	}
	for _, p := range e.pools {
		if p.network.Contains(ip.IP()) {
			return true
		}
	}
	return false
}

func (e *Engine) GetFakeIPForDomain(domain string, ipv4, ipv6 bool) []net.Address {
	var ips []net.Address
	for _, p := range e.pools {
		isIPv4 := p.network.IP.To4() != nil
		if (isIPv4 && ipv4) || (!isIPv4 && ipv6) {
			ips = append(ips, p.allocate(domain))
		}
	}
	return ips
}

func (p *pool) allocate(domain string) net.Address {
	p.mu.Lock()
	defer p.mu.Unlock()
	if ip, ok := p.mappings.Get(domain); ok {
		return ip.(net.Address)
	}

	// Probe the host bits starting at the current millisecond. Keep the
	// full address width, including leading zeroes, when wrapping the pool.
	ip := make(net.IP, len(p.network.IP))
	for offset := uint64(time.Now().UnixMilli()); ; offset++ {
		n := offset
		for i := len(ip) - 1; i >= 0; i-- {
			ip[i] = p.network.IP[i] | (byte(n) &^ p.network.Mask[i])
			n >>= 8
		}
		addr := net.IPAddress(ip)
		if _, used := p.mappings.PeekKeyFromValue(addr); !used {
			p.mappings.Put(domain, addr)
			return addr
		}
	}
}

func (e *Engine) GetDomainFromFakeDNS(ip net.Address) string {
	if !ip.Family().IsIP() {
		return ""
	}
	for _, p := range e.pools {
		if p.network.Contains(ip.IP()) {
			if domain, ok := p.mappings.GetKeyFromValue(ip); ok {
				return domain.(string)
			}
		}
	}
	return ""
}
