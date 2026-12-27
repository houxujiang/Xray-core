package dispatcher

import (
	"context"

	"github.com/xtls/xray-core/app/dns/fakedns"
	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/protocol"
	"github.com/xtls/xray-core/common/protocol/bittorrent"
	"github.com/xtls/xray-core/common/protocol/http"
	"github.com/xtls/xray-core/common/protocol/quic"
	"github.com/xtls/xray-core/common/protocol/tls"
)

type SniffResult interface {
	Protocol() string
	Domain() string
}

type Sniffer struct {
	fakeDNS *fakedns.Engine
	network net.Network
	pending []protocolSniffer
}

type protocolSniffer uint8

const (
	sniffHTTP protocolSniffer = iota
	sniffTLS
	sniffBitTorrent
	sniffQUIC
	sniffUTP
)

func NewSniffer(fakeDNS *fakedns.Engine) *Sniffer {
	return &Sniffer{fakeDNS: fakeDNS}
}

var errUnknownContent = errors.New("unknown content")

func (s *Sniffer) Sniff(ctx context.Context, payload []byte, network net.Network) (SniffResult, error) {
	if s.network != network || s.pending == nil {
		switch network {
		case net.Network_TCP:
			s.pending = []protocolSniffer{sniffHTTP, sniffTLS, sniffBitTorrent}
		case net.Network_UDP:
			s.pending = []protocolSniffer{sniffQUIC, sniffUTP}
		default:
			return nil, errUnknownContent
		}
		s.network = network
	}
	// Retry only undecided protocols. A recognized partial header owns the next attempt.
	pending := s.pending[:0]
	for _, kind := range s.pending {
		var result SniffResult
		var err error
		switch kind {
		case sniffHTTP:
			result, err = http.SniffHTTP(payload, ctx)
		case sniffTLS:
			result, err = tls.SniffTLS(payload)
		case sniffBitTorrent:
			result, err = bittorrent.SniffBittorrent(payload)
		case sniffQUIC:
			result, err = quic.SniffQUIC(payload)
		case sniffUTP:
			result, err = bittorrent.SniffUTP(payload)
		}
		switch err {
		case nil:
			if result != nil {
				return result, nil
			}
		case common.ErrNoClue:
			pending = append(pending, kind)
		case protocol.ErrProtoNeedMoreData:
			s.pending = append(s.pending[:0], kind)
			return nil, err
		}
	}
	s.pending = pending
	if len(pending) > 0 {
		return nil, common.ErrNoClue
	}
	return nil, errUnknownContent
}

func CompositeResult(domainResult SniffResult, protocolResult SniffResult) SniffResult {
	return &compositeResult{domainResult: domainResult, protocolResult: protocolResult}
}

type compositeResult struct {
	domainResult   SniffResult
	protocolResult SniffResult
}

func (c compositeResult) Protocol() string {
	return c.protocolResult.Protocol()
}

func (c compositeResult) Domain() string {
	return c.domainResult.Domain()
}

func (c compositeResult) ProtocolForDomainResult() string {
	return c.domainResult.Protocol()
}

type SnifferResultComposite interface {
	ProtocolForDomainResult() string
}

type SnifferIsProtoSubsetOf interface {
	IsProtoSubsetOf(protocolName string) bool
}
