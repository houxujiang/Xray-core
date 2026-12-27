package fakedns

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/uuid"
	"golang.org/x/sync/errgroup"
)

var ipPrefix = "198.1"

func newTestEngine(t *testing.T, cidr string, size int64) *Engine {
	t.Helper()
	e, err := New(&FakeDnsPoolMulti{Pools: []*FakeDnsPool{{IpPool: cidr, LruSize: size}}})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestInvalidPools(t *testing.T) {
	for _, config := range []*FakeDnsPoolMulti{
		nil,
		{},
		{Pools: []*FakeDnsPool{nil}},
		{Pools: []*FakeDnsPool{{IpPool: "bad", LruSize: 1}}},
		{Pools: []*FakeDnsPool{{IpPool: FakeIPv4Pool, LruSize: -1}}},
		{Pools: []*FakeDnsPool{{IpPool: FakeIPv4Pool, LruSize: 1}, {IpPool: "192.0.2.0/30", LruSize: 4}}},
	} {
		if _, err := New(config); err == nil {
			t.Fatalf("accepted invalid pools: %v", config)
		}
	}
}

func TestPoolOverlap(t *testing.T) {
	for _, tc := range []struct {
		first, second string
		overlap       bool
	}{
		{"198.18.0.0/30", "198.18.0.0/30", true},
		{"198.18.0.0/24", "198.18.0.129/25", true},
		{"2001:2::/48", "2001:2:0:1::/64", true},
		{"198.18.0.0/24", "::ffff:198.18.0.0/120", true},
		{"198.18.0.0/25", "198.18.0.128/25", false},
		{FakeIPv4Pool, FakeIPv6Pool, false},
	} {
		pools := []*FakeDnsPool{{IpPool: tc.first, LruSize: 3}, {IpPool: tc.second, LruSize: 1}}
		for range 2 {
			_, err := New(&FakeDnsPoolMulti{Pools: pools})
			if (err != nil) != tc.overlap {
				t.Errorf("pools %s and %s: overlap=%t, err=%v", pools[0].IpPool, pools[1].IpPool, tc.overlap, err)
			}
			pools[0], pools[1] = pools[1], pools[0]
		}
	}
}

func TestPoolWrap(t *testing.T) {
	for _, cidr := range []string{"0.0.0.0/30", "::/126"} {
		e := newTestEngine(t, cidr, 3)
		for i := range 12 {
			name := strconv.Itoa(i)
			addr := e.GetFakeIPForDomain(name, true, true)[0]
			if !e.IsIPInIPPool(addr) || e.GetDomainFromFakeDNS(addr) != name {
				t.Fatalf("pool %s: invalid address %v for %s", cidr, addr, name)
			}
		}
	}
}

func TestEngineCreateMapping(t *testing.T) {
	fkdns := newTestEngine(t, FakeIPv4Pool, 65535)

	addr := fkdns.GetFakeIPForDomain("fakednstest.example.com", true, true)
	assert.Equal(t, ipPrefix, addr[0].IP().String()[0:len(ipPrefix)])
}

func TestEngineCreateMappingMany(t *testing.T) {
	fkdns := newTestEngine(t, FakeIPv4Pool, 65535)

	addr := fkdns.GetFakeIPForDomain("fakednstest.example.com", true, true)
	assert.Equal(t, ipPrefix, addr[0].IP().String()[0:len(ipPrefix)])

	addr2 := fkdns.GetFakeIPForDomain("fakednstest2.example.com", true, true)
	assert.Equal(t, ipPrefix, addr2[0].IP().String()[0:len(ipPrefix)])
	assert.NotEqual(t, addr[0].IP().String(), addr2[0].IP().String())
}

func TestEngineCreateMappingManyAndResolve(t *testing.T) {
	fkdns := newTestEngine(t, FakeIPv4Pool, 65535)

	addr := fkdns.GetFakeIPForDomain("fakednstest.example.com", true, true)
	addr2 := fkdns.GetFakeIPForDomain("fakednstest2.example.com", true, true)

	{
		result := fkdns.GetDomainFromFakeDNS(addr[0])
		assert.Equal(t, "fakednstest.example.com", result)
	}

	{
		result := fkdns.GetDomainFromFakeDNS(addr2[0])
		assert.Equal(t, "fakednstest2.example.com", result)
	}
}

func TestEngineCreateMappingManySingleDomain(t *testing.T) {
	fkdns := newTestEngine(t, FakeIPv4Pool, 65535)

	addr := fkdns.GetFakeIPForDomain("fakednstest.example.com", true, true)
	addr2 := fkdns.GetFakeIPForDomain("fakednstest.example.com", true, true)
	assert.Equal(t, addr[0].IP().String(), addr2[0].IP().String())
}

func TestGetFakeIPForDomainConcurrently(t *testing.T) {
	fkdns := newTestEngine(t, FakeIPv4Pool, 65535)

	total := 200
	addr := make([][]net.Address, total)
	var errg errgroup.Group
	for i := 0; i < total; i++ {
		errg.Go(testGetFakeIP(i, addr, fkdns))
	}
	errg.Wait()
	for i := 0; i < total; i++ {
		for j := i + 1; j < total; j++ {
			assert.NotEqual(t, addr[i][0].IP().String(), addr[j][0].IP().String())
		}
	}
}

func testGetFakeIP(index int, addr [][]net.Address, fkdns *Engine) func() error {
	return func() error {
		addr[index] = fkdns.GetFakeIPForDomain("fakednstest"+strconv.Itoa(index)+".example.com", true, true)
		return nil
	}
}

func TestEngineCreateMappingAndRollOver(t *testing.T) {
	fkdns := newTestEngine(t, FakeIPv4Pool, 256)

	addr := fkdns.GetFakeIPForDomain("fakednstest.example.com", true, true)
	addr2 := fkdns.GetFakeIPForDomain("fakednstest2.example.com", true, true)

	for i := 0; i <= 8192; i++ {
		{
			result := fkdns.GetDomainFromFakeDNS(addr[0])
			assert.Equal(t, "fakednstest.example.com", result)
		}

		{
			result := fkdns.GetDomainFromFakeDNS(addr2[0])
			assert.Equal(t, "fakednstest2.example.com", result)
		}

		{
			uuid := uuid.New()
			domain := uuid.String() + ".fakednstest.example.com"
			tempAddr := fkdns.GetFakeIPForDomain(domain, true, true)
			rsaddr := tempAddr[0].IP().String()

			result := fkdns.GetDomainFromFakeDNS(net.ParseAddress(rsaddr))
			assert.Equal(t, domain, result)
		}
	}
}

func TestFakeDNSMulti(t *testing.T) {
	fakeMulti, err := New(
		&FakeDnsPoolMulti{
			Pools: []*FakeDnsPool{{
				IpPool:  "240.0.0.0/12",
				LruSize: 256,
			}, {
				IpPool:  "fddd:c5b4:ff5f:f4f0::/64",
				LruSize: 256,
			}},
		},
	)
	common.Must(err)

	t.Run("checkInRange", func(t *testing.T) {
		t.Run("ipv4", func(t *testing.T) {
			inPool := fakeMulti.IsIPInIPPool(net.IPAddress([]byte{240, 0, 0, 5}))
			assert.True(t, inPool)
		})
		t.Run("ipv6", func(t *testing.T) {
			ip, err := net.ResolveIPAddr("ip", "fddd:c5b4:ff5f:f4f0::5")
			assert.Nil(t, err)
			inPool := fakeMulti.IsIPInIPPool(net.IPAddress(ip.IP))
			assert.True(t, inPool)
		})
		t.Run("ipv4_inverse", func(t *testing.T) {
			inPool := fakeMulti.IsIPInIPPool(net.IPAddress([]byte{241, 0, 0, 5}))
			assert.False(t, inPool)
		})
		t.Run("ipv6_inverse", func(t *testing.T) {
			ip, err := net.ResolveIPAddr("ip", "fcdd:c5b4:ff5f:f4f0::5")
			assert.Nil(t, err)
			inPool := fakeMulti.IsIPInIPPool(net.IPAddress(ip.IP))
			assert.False(t, inPool)
		})
	})

	t.Run("allocateTwoAddressForTwoPool", func(t *testing.T) {
		address := fakeMulti.GetFakeIPForDomain("fakednstest.example.com", true, true)
		assert.Len(t, address, 2, "should be 2 address one for each pool")
		t.Run("eachOfThemShouldResolve:0", func(t *testing.T) {
			domain := fakeMulti.GetDomainFromFakeDNS(address[0])
			assert.Equal(t, "fakednstest.example.com", domain)
		})
		t.Run("eachOfThemShouldResolve:1", func(t *testing.T) {
			domain := fakeMulti.GetDomainFromFakeDNS(address[1])
			assert.Equal(t, "fakednstest.example.com", domain)
		})
	})

	t.Run("understandIPTypeSelector", func(t *testing.T) {
		t.Run("ipv4", func(t *testing.T) {
			address := fakeMulti.GetFakeIPForDomain("fakednstestipv4.example.com", true, false)
			assert.Len(t, address, 1, "should be 1 address")
			assert.True(t, address[0].Family().IsIPv4())
		})
		t.Run("ipv6", func(t *testing.T) {
			address := fakeMulti.GetFakeIPForDomain("fakednstestipv6.example.com", false, true)
			assert.Len(t, address, 1, "should be 1 address")
			assert.True(t, address[0].Family().IsIPv6())
		})
		t.Run("ipv46", func(t *testing.T) {
			address := fakeMulti.GetFakeIPForDomain("fakednstestipv46.example.com", true, true)
			assert.Len(t, address, 2, "should be 2 address")
			assert.True(t, address[0].Family().IsIPv4())
			assert.True(t, address[1].Family().IsIPv6())
		})
	})
}
