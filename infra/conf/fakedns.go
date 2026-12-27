package conf

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"

	"github.com/xtls/xray-core/app/dns/fakedns"
	"github.com/xtls/xray-core/common/errors"
)

type FakeDNSPoolElementConfig struct {
	IPPool  string `json:"ipPool"`
	LRUSize int64  `json:"poolSize"`
}

type FakeDNSConfig struct {
	pools  []*FakeDNSPoolElementConfig
	single bool // Preserve the object form on a JSON round trip.
}

func (f *FakeDNSConfig) MarshalJSON() ([]byte, error) {
	if len(f.pools) == 0 {
		return nil, errors.New("no FakeDNS pools configured")
	}
	if f.single {
		return json.Marshal(f.pools[0])
	}
	return json.Marshal(f.pools)
}

func (f *FakeDNSConfig) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	var pools []*FakeDNSPoolElementConfig
	single := len(data) > 0 && data[0] == '{'
	if single {
		var pool FakeDNSPoolElementConfig
		if err := json.Unmarshal(data, &pool); err != nil {
			return err
		}
		pools = []*FakeDNSPoolElementConfig{&pool}
	} else if err := json.Unmarshal(data, &pools); err != nil {
		return err
	}
	if len(pools) == 0 {
		return errors.New("no FakeDNS pools configured")
	}
	for i, pool := range pools {
		if pool == nil {
			return errors.New("null FakeDNS pool at index ", i)
		}
	}
	*f = FakeDNSConfig{pools: pools, single: single}
	return nil
}

func (f *FakeDNSConfig) Build() (*fakedns.FakeDnsPoolMulti, error) {
	if len(f.pools) == 0 {
		return nil, errors.New("no FakeDNS pools configured")
	}
	config := &fakedns.FakeDnsPoolMulti{Pools: make([]*fakedns.FakeDnsPool, len(f.pools))}
	for i, pool := range f.pools {
		config.Pools[i] = &fakedns.FakeDnsPool{IpPool: pool.IPPool, LruSize: pool.LRUSize}
	}
	return config, nil
}

type FakeDNSPostProcessingStage struct{}

func (FakeDNSPostProcessingStage) Process(config *Config) error {
	fakeDNSInUse := false
	isIPv4Enable, isIPv6Enable := true, true

	if config.DNSConfig != nil {
		for _, v := range config.DNSConfig.Servers {
			if v.Address.Family().IsDomain() && strings.EqualFold(v.Address.Domain(), "fakedns") {
				fakeDNSInUse = true
			}
		}

		switch strings.ToLower(config.DNSConfig.QueryStrategy) {
		case "useip4", "useipv4", "use_ip4", "use_ipv4", "use_ip_v4", "use-ip4", "use-ipv4", "use-ip-v4":
			isIPv4Enable, isIPv6Enable = true, false
		case "useip6", "useipv6", "use_ip6", "use_ipv6", "use_ip_v6", "use-ip6", "use-ipv6", "use-ip-v6":
			isIPv4Enable, isIPv6Enable = false, true
		}
	}

	if fakeDNSInUse {
		// Add a Fake DNS Config if there is none
		if config.FakeDNS == nil {
			size := int64(32768)
			if isIPv4Enable != isIPv6Enable {
				size = 65535
			}
			var pools []*FakeDNSPoolElementConfig
			if isIPv4Enable {
				pools = append(pools, &FakeDNSPoolElementConfig{IPPool: fakedns.FakeIPv4Pool, LRUSize: size})
			}
			if isIPv6Enable {
				pools = append(pools, &FakeDNSPoolElementConfig{IPPool: fakedns.FakeIPv6Pool, LRUSize: size})
			}
			config.FakeDNS = &FakeDNSConfig{pools: pools, single: len(pools) == 1}
		}

		// Check if there is a Inbound with necessary sniffer on
		for _, v := range config.InboundConfigs {
			if v.SniffingConfig != nil && v.SniffingConfig.Enabled {
				for _, d := range v.SniffingConfig.DestOverride {
					if strings.EqualFold(d, "fakedns") || strings.EqualFold(d, "fakedns+others") {
						return nil
					}
				}
			}
		}
		errors.LogWarning(context.Background(), "Defined FakeDNS but haven't enabled FakeDNS destOverride at any inbound.")
	}

	return nil
}
