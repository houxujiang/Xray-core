package command

import (
	"strings"

	"github.com/xtls/xray-core/app/router"
	"github.com/xtls/xray-core/common/net"
)

func AsRoutingContext(r *RoutingContext) *router.Context {
	return &router.Context{
		InboundTag: r.InboundTag,
		Network:    r.Network,
		IPs: &router.IPs{
			Source: mapBytesToIPs(r.SourceIPs),
			Target: mapBytesToIPs(r.TargetIPs),
			Local:  mapBytesToIPs(r.LocalIPs),
		},
		SourcePort:   net.Port(r.SourcePort),
		TargetPort:   net.Port(r.TargetPort),
		LocalPort:    net.Port(r.LocalPort),
		TargetDomain: r.TargetDomain,
		Protocol:     r.Protocol,
		User:         r.User,
		UserLevel:    uint16(r.UserLevel),
		Attributes:   r.Attributes,
		VlessRoute:   net.Port(r.VlessRoute),
	}
}

type routeFields []string

// Resolve prefixes once per subscription, including overlapping selectors.
func selectFields(prefixes []string) routeFields {
	all := routeFields{
		"inbound", "network", "ip_source", "ip_target", "ip_local",
		"port_source", "port_target", "port_local", "user_level", "domain",
		"protocol", "user", "attributes", "outbound_group", "outbound",
	}
	if len(prefixes) == 0 {
		return all
	}
	selected := all[:0]
	for _, field := range all {
		for _, prefix := range prefixes {
			if strings.HasPrefix(field, prefix) {
				selected = append(selected, field)
				break
			}
		}
	}
	return selected
}

func (fields routeFields) message(r router.Route) *RoutingContext {
	s := new(RoutingContext)
	for _, field := range fields {
		switch field {
		case "inbound":
			s.InboundTag = r.InboundTag
		case "network":
			s.Network = r.Network
		case "ip_source":
			s.SourceIPs = mapIPsToBytes(r.GetSourceIPs())
		case "ip_target":
			s.TargetIPs = mapIPsToBytes(r.GetTargetIPs())
		case "ip_local":
			s.LocalIPs = mapIPsToBytes(r.GetLocalIPs())
		case "port_source":
			s.SourcePort = uint32(r.SourcePort)
		case "port_target":
			s.TargetPort = uint32(r.TargetPort)
		case "port_local":
			s.LocalPort = uint32(r.LocalPort)
		case "user_level":
			s.UserLevel = uint32(r.UserLevel)
		case "domain":
			s.TargetDomain = r.TargetDomain
		case "protocol":
			s.Protocol = r.Protocol
		case "user":
			s.User = r.User
		case "attributes":
			s.Attributes = r.Attributes
		case "outbound_group":
			s.OutboundGroupTags = r.OutboundGroupTags
		case "outbound":
			s.OutboundTag = r.OutboundTag
		}
	}
	return s
}

func mapBytesToIPs(bytes [][]byte) []net.IP {
	var ips []net.IP
	for _, rawIP := range bytes {
		ips = append(ips, net.IP(rawIP))
	}
	return ips
}

func mapIPsToBytes(ips []net.IP) [][]byte {
	var bytes [][]byte
	for _, ip := range ips {
		bytes = append(bytes, []byte(ip))
	}
	return bytes
}
