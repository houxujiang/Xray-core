package router

import (
	"context"
	"sync"

	"github.com/xtls/xray-core/app/dns/types"
	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
)

// IPs carries explicit address lists for route probes without a live session.
type IPs struct {
	Source, Target, Local []net.IP
}

// Context is the input to one route lookup.
type Context struct {
	InboundTag     string
	TargetDomain   string
	Protocol       string
	User           string
	Attributes     map[string]string
	IPs            *IPs
	Network        net.Network
	SourcePort     net.Port
	TargetPort     net.Port
	LocalPort      net.Port
	VlessRoute     net.Port
	UserLevel      uint16
	SkipDNSResolve bool

	ctx      context.Context
	outbound *session.Outbound
	lookup   *targetLookup
}

// Session addresses are converted only when a rule requests them.
func endpointIPs(d net.Destination) []net.IP {
	if d.IsValid() && d.Address != nil && d.Address.Family().IsIP() {
		return []net.IP{d.Address.IP()}
	}
	return nil
}

func (c *Context) inbound() *session.Inbound {
	if c.ctx == nil {
		return nil
	}
	return session.InboundFromContext(c.ctx)
}

func (c *Context) GetSourceIPs() []net.IP {
	if in := c.inbound(); in != nil {
		return endpointIPs(in.Source)
	}
	if c.IPs != nil {
		return c.IPs.Source
	}
	return nil
}

func (c *Context) GetLocalIPs() []net.IP {
	if in := c.inbound(); in != nil {
		return endpointIPs(in.Local)
	}
	if c.IPs != nil {
		return c.IPs.Local
	}
	return nil
}

func (c *Context) originalIPs() []net.IP {
	if c.outbound != nil {
		return endpointIPs(c.outbound.Target)
	}
	if c.IPs != nil {
		return c.IPs.Target
	}
	return nil
}

func ContextFromSession(ctx context.Context) *Context {
	outbounds := session.OutboundsFromContext(ctx)
	c := &Context{ctx: ctx}
	if in := c.inbound(); in != nil {
		c.InboundTag, c.VlessRoute = in.Tag, in.VlessRoute
		if in.Source.IsValid() {
			c.SourcePort = in.Source.Port
		}
		if in.Local.IsValid() {
			c.LocalPort = in.Local.Port
		}
		if in.User != nil {
			c.User, c.UserLevel = in.User.Email, uint16(in.User.Level)
		}
	}
	if len(outbounds) > 0 {
		c.outbound = outbounds[len(outbounds)-1]
	}
	if ob := c.outbound; ob != nil {
		c.Network = ob.Target.Network
		if ob.Target.IsValid() {
			c.TargetPort = ob.Target.Port
			if ob.RouteTarget.IsValid() && ob.RouteTarget.Address != nil && ob.RouteTarget.Address.Family().IsDomain() {
				c.TargetDomain = ob.RouteTarget.Address.Domain()
			} else if ob.Target.Address != nil && ob.Target.Address.Family().IsDomain() {
				c.TargetDomain = ob.Target.Address.Domain()
			}
		}
	}
	if content := session.ContentFromContext(ctx); content != nil {
		c.Protocol, c.Attributes, c.SkipDNSResolve = content.Protocol, content.Attributes, content.SkipDNSResolve
	}
	return c
}

// TestRoute and routing statistics subscribers can read the same result concurrently.
type targetLookup struct {
	sync.Mutex
	ctx    context.Context
	client dns.Client
	ips    []net.IP
}

// Keep resolution local to this pass. Webhooks see the original destination.
func (r *Router) withDNS(c *Context) *Context {
	if c.TargetDomain == "" {
		return c
	}
	resolved := *c
	queryCtx := c.ctx
	if queryCtx == nil {
		queryCtx = r.ctx
	}
	resolved.lookup = &targetLookup{ctx: queryCtx, client: r.dns}
	return &resolved
}

// GetTargetIPs resolves a domain at most once, retaining the original IPs on error.
func (c *Context) GetTargetIPs() []net.IP {
	q := c.lookup
	if q == nil {
		return c.originalIPs()
	}
	q.Lock()
	defer q.Unlock()
	if q.client != nil {
		ips, _, err := q.client.LookupIP(q.ctx, c.TargetDomain, dns.IPOption{IPv4Enable: true, IPv6Enable: true})
		q.client = nil
		if err != nil {
			q.ips = c.originalIPs()
			errors.LogInfoInner(q.ctx, err, "resolve ip for ", c.TargetDomain)
		} else {
			q.ips = ips
		}
	}
	return q.ips
}

func (c *Context) processEndpoints() (network, source string, sourcePort uint16, target string, targetPort uint16, err error) {
	sources := c.GetSourceIPs()
	if len(sources) == 0 {
		err = errors.New("process lookup requires a source IP")
		return
	}
	switch c.Network {
	case net.Network_TCP, net.Network_UDP:
		network = c.Network.SystemString()
	default:
		err = errors.New("process lookup requires TCP or UDP")
		return
	}
	source, sourcePort = sources[0].String(), uint16(c.SourcePort)
	if c.outbound != nil {
		dst := c.outbound.OriginalTarget
		if dst.Address != nil && dst.Address.Family().IsIP() {
			target, targetPort = dst.Address.IP().String(), uint16(dst.Port)
		}
	}
	return
}
