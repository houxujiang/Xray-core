package dns

import (
	"context"
	"strings"

	"github.com/xtls/xray-core/app/dns/luadns"
	featureDNS "github.com/xtls/xray-core/app/dns/types"
	"github.com/xtls/xray-core/common/errors"
	xlua "github.com/xtls/xray-core/common/lua"
	"github.com/xtls/xray-core/common/net"
	lua "github.com/yuin/gopher-lua"
)

func (s *DNS) ServerIDs() []string {
	ids := make([]string, len(s.clients))
	for i, c := range s.clients {
		ids[i] = c.id
	}
	return ids
}

func (s *DNS) QueryServer(ctx context.Context, index int, domain string, option featureDNS.IPOption) ([]net.IP, uint32, error) {
	if index < 0 || index >= len(s.clients) {
		return nil, 0, errors.New("invalid DNS server index: ", index)
	}
	client := s.clients[index]
	if !option.FakeEnable && strings.EqualFold(client.Name(), "FakeDNS") {
		return nil, 0, featureDNS.ErrEmptyResponse
	}
	return client.QueryIP(context.WithValue(ctx, dnsKey{}, s), domain, option)
}

func (s *DNS) registerLua(L *lua.LState) {
	luadns.Register(L, nil, s)
}

// callLuaQuery runs HandleDNSQuery and leaves (ips, ttl, err) on the stack.
func callLuaQuery(L *lua.LState, domain string, option featureDNS.IPOption) error {
	fn := L.GetGlobal("HandleDNSQuery")
	if fn.Type() != lua.LTFunction {
		return errors.New("DNS script must define HandleDNSQuery(...)")
	}

	return L.CallByParam(lua.P{Fn: fn, NRet: 3, Protect: true},
		lua.LString(strings.ToLower(domain)),
		lua.LBool(option.IPv4Enable),
		lua.LBool(option.IPv6Enable),
		lua.LBool(option.FakeEnable))
}

// readLuaQueryResult reads (ips, ttl, err) from the stack without copying the IPs.
func readLuaQueryResult(L *lua.LState) ([]net.IP, uint32, error) {
	if err := xlua.ReadError(L.Get(-1), "DNS script error must be an error or string"); err != nil {
		return nil, 0, err
	}

	ttl, err := xlua.ReadUint32(L.Get(-2), "DNS script returned invalid TTL")
	if err != nil {
		return nil, 0, err
	}

	addresses := L.Get(-3)
	if addresses == lua.LNil {
		return nil, 0, featureDNS.ErrEmptyResponse
	}
	ips, err := xlua.ReadUserData[[]net.IP](addresses, "DNS script IPs must be native IP slice userdata")
	if err != nil {
		return nil, 0, err
	}
	if len(ips) == 0 {
		return nil, 0, featureDNS.ErrEmptyResponse
	}

	return ips, ttl, nil
}
