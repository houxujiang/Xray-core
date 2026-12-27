// Package luadns binds xray.dns for DNS and router scripts without importing
// the dispatcher or making the DNS client contract depend on Lua.
package luadns

import (
	"context"

	"github.com/xtls/xray-core/app/dns/types"
	xlua "github.com/xtls/xray-core/common/lua"
	"github.com/xtls/xray-core/common/net"
	lua "github.com/yuin/gopher-lua"
)

// Servers exposes configured upstreams in order. IDs need not be unique.
type Servers interface {
	ServerIDs() []string
	QueryServer(context.Context, int, string, dns.IPOption) ([]net.IP, uint32, error)
}

// Register exposes only the upstreams to DNS scripts, preventing recursion.
// Router scripts also have access to the client's normal resolver.
func Register(L *lua.LState, client dns.Client, servers Servers) {
	L.PreloadModule("xray.dns", func(L *lua.LState) int {
		module := L.CreateTable(0, 2)
		pushIPs := xlua.NewReadOnlySlicePusher[net.IP](L)
		if servers != nil {
			ids := servers.ServerIDs()
			list := L.CreateTable(len(ids), 0)
			for i, id := range ids {
				server := L.CreateTable(0, 2)
				server.RawSetString("ID", lua.LString(id))
				server.RawSetString("Query", L.NewFunction(func(L *lua.LState) int {
					domain, option := queryArgs(L, 2, "server:Query")
					ips, ttl, err := servers.QueryServer(L.Context(), i, domain, option)
					pushIPs(L, ips)
					xlua.PushNumber(L, ttl)
					xlua.PushError(L, err)
					return 3
				}))
				list.RawSetInt(i+1, server)
			}
			module.RawSetString("Servers", list)
		}
		if client != nil {
			module.RawSetString("Query", L.NewFunction(func(L *lua.LState) int {
				domain, option := queryArgs(L, 1, "dns.Query")
				ips, ttl, err := client.LookupIP(L.Context(), domain, option)
				pushIPs(L, ips)
				xlua.PushNumber(L, ttl)
				xlua.PushError(L, err)
				return 3
			}))
		}
		L.Push(module)
		return 1
	})
}

func queryArgs(L *lua.LState, first int, name string) (string, dns.IPOption) {
	domain, ok := L.Get(first).(lua.LString)
	if !ok {
		L.RaiseError("%s requires a domain", name)
	}
	option := dns.IPOption{IPv4Enable: L.CheckBool(first + 1), IPv6Enable: L.CheckBool(first + 2), FakeEnable: L.CheckBool(first + 3)}
	if L.Context() == nil {
		L.RaiseError("%s requires an active DNS query", name)
	}
	return string(domain), option
}
