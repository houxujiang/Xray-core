package conf_test

import (
	"encoding/json"
	"testing"

	"github.com/xtls/xray-core/infra/conf"
)

func TestFakeDNSReplacePools(t *testing.T) {
	const v4 = `{"ipPool":"198.18.0.0/15","poolSize":16}`
	const v6 = `{"ipPool":"2001:2::/48","poolSize":32}`
	var cfg conf.Config
	for _, tc := range []struct {
		input string
		first string
		count int
	}{
		{v4, "198.18.0.0/15", 1},
		{"[" + v6 + "]", "2001:2::/48", 1},
		{"[" + v4 + "," + v6 + "]", "198.18.0.0/15", 2},
		{v6, "2001:2::/48", 1},
	} {
		if err := json.Unmarshal([]byte(`{"fakeDns":`+tc.input+`}`), &cfg); err != nil {
			t.Fatal(err)
		}
		got, err := cfg.FakeDNS.Build()
		if err != nil || len(got.Pools) != tc.count || got.Pools[0].IpPool != tc.first {
			t.Fatalf("build %s: %v, %v", tc.input, got, err)
		}
		if data, err := json.Marshal(cfg.FakeDNS); err != nil || string(data) != tc.input {
			t.Fatalf("round trip %s: %s, %v", tc.input, data, err)
		}
	}
	for _, invalid := range []string{"[null]", "[" + v4 + ",null]", "[]", `{"poolSize":"bad"}`} {
		if err := json.Unmarshal([]byte(`{"fakeDns":`+invalid+`}`), &cfg); err == nil {
			t.Errorf("accepted %s", invalid)
		}
		if data, err := json.Marshal(cfg.FakeDNS); err != nil || string(data) != v6 {
			t.Fatalf("invalid %s replaced prior config with %s, %v", invalid, data, err)
		}
	}
}

func TestFakeDNSDefaultPools(t *testing.T) {
	for strategy, want := range map[string]string{
		"UseIPv4": `{"ipPool":"198.18.0.0/15","poolSize":65535}`,
		"UseIPv6": `{"ipPool":"2001:2::/48","poolSize":65535}`,
		"UseIP":   `[{"ipPool":"198.18.0.0/15","poolSize":32768},{"ipPool":"2001:2::/48","poolSize":32768}]`,
	} {
		var cfg conf.Config
		if err := json.Unmarshal([]byte(`{"dns":{"servers":["fakedns"],"queryStrategy":"`+strategy+`"}}`), &cfg); err != nil {
			t.Fatal(err)
		}
		if _, err := cfg.Build(); err != nil {
			t.Fatal(err)
		}
		if data, err := json.Marshal(cfg.FakeDNS); err != nil || string(data) != want {
			t.Fatalf("default pools for %s: %s, %v", strategy, data, err)
		}
	}
}
