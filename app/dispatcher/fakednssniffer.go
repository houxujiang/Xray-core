package dispatcher

import (
	"context"
	"strings"

	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
)

func (s *Sniffer) SniffMetadata(ctx context.Context) (SniffResult, error) {
	if s.fakeDNS == nil {
		return nil, common.ErrNoClue
	}
	outbounds := session.OutboundsFromContext(ctx)
	if len(outbounds) == 0 {
		return nil, common.ErrNoClue
	}
	target := outbounds[len(outbounds)-1].Target
	if (target.Network != net.Network_TCP && target.Network != net.Network_UDP) || target.Address == nil {
		return nil, common.ErrNoClue
	}
	domain := s.fakeDNS.GetDomainFromFakeDNS(target.Address)
	if domain == "" {
		return nil, common.ErrNoClue
	}
	errors.LogInfo(ctx, "fake dns got domain: ", domain, " for ip: ", target.Address)
	return &fakeDNSSniffResult{domainName: domain}, nil
}

type fakeDNSSniffResult struct {
	domainName string
}

func (fakeDNSSniffResult) Protocol() string {
	return "fakedns"
}

func (f fakeDNSSniffResult) Domain() string {
	return f.domainName
}

type DNSThenOthersSniffResult struct {
	domainName           string
	protocolOriginalName string
}

func (f DNSThenOthersSniffResult) IsProtoSubsetOf(protocolName string) bool {
	return strings.HasPrefix(protocolName, f.protocolOriginalName)
}

func (DNSThenOthersSniffResult) Protocol() string {
	return "fakedns+others"
}

func (f DNSThenOthersSniffResult) Domain() string {
	return f.domainName
}
