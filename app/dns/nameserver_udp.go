package dns

import (
	"context"
	"io"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xtls/xray-core/app/dispatcher"
	dns_feature "github.com/xtls/xray-core/app/dns/types"
	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/protocol/dns"
	"github.com/xtls/xray-core/common/task"
	"golang.org/x/net/dns/dnsmessage"
)

// ClassicNameServer implemented traditional UDP DNS.
type ClassicNameServer struct {
	sync.RWMutex
	cacheController *CacheController
	address         *net.Destination
	requests        map[uint16]*udpDnsRequest
	udpServer       *dispatcher.UDPDispatcher
	reading         bool
	reader          sync.WaitGroup
	requestsCleanup *task.Periodic
	reqID           uint32
	clientIP        net.IP
}

type udpDnsRequest struct {
	dnsRequest
	ctx context.Context
}

// NewClassicNameServer creates udp server object for remote resolving.
func NewClassicNameServer(address net.Destination, dispatcher *dispatcher.Dispatcher, disableCache bool, serveStale bool, serveExpiredTTL uint32, clientIP net.IP) *ClassicNameServer {
	return newClassicNameServer(address, dispatcher.NewUDPDispatcher(), disableCache, serveStale, serveExpiredTTL, clientIP)
}

func newClassicNameServer(address net.Destination, server *dispatcher.UDPDispatcher, disableCache, serveStale bool, serveExpiredTTL uint32, clientIP net.IP) *ClassicNameServer {
	// default to 53 if unspecific
	if address.Port == 0 {
		address.Port = net.Port(53)
	}

	s := &ClassicNameServer{
		cacheController: NewCacheController(strings.ToUpper(address.String()), disableCache, serveStale, serveExpiredTTL),
		address:         &address,
		requests:        make(map[uint16]*udpDnsRequest),
		udpServer:       server,
		clientIP:        clientIP,
	}
	s.requestsCleanup = &task.Periodic{
		Interval: time.Minute,
		Execute:  s.RequestsCleanup,
	}

	errors.LogInfo(context.Background(), "DNS: created UDP client initialized for ", address.NetAddr())
	return s
}

// Close implements common.Closable.
func (s *ClassicNameServer) Close() error {
	s.Lock()
	s.requests = nil
	s.Unlock()
	err := s.udpServer.Close()
	s.reader.Wait()
	return errors.Combine(err, s.requestsCleanup.Close(), s.cacheController.Close())
}

// NewUDPNameServer creates a UDP DNS client from a URL.
func NewUDPNameServer(url *url.URL, d *dispatcher.Dispatcher, local bool, disableCache bool, serveStale bool, serveExpiredTTL uint32, clientIP net.IP) (*ClassicNameServer, error) {
	if url.Hostname() == "" {
		return nil, errors.New("missing UDP nameserver host")
	}
	port := net.Port(53)
	if url.Port() != "" {
		var err error
		if port, err = net.PortFromString(url.Port()); err != nil {
			return nil, err
		}
	}
	var server *dispatcher.UDPDispatcher
	if local {
		server = dispatcher.NewLocalUDPDispatcher()
	} else {
		server = d.NewUDPDispatcher()
	}
	s := newClassicNameServer(net.UDPDestination(net.ParseAddress(url.Hostname()), port), server, disableCache, serveStale, serveExpiredTTL, clientIP)
	if local {
		s.cacheController.name = "UDPL//" + s.address.NetAddr()
	}
	return s, nil
}

// Name implements Server.
func (s *ClassicNameServer) Name() string {
	return s.cacheController.name
}

// IsDisableCache implements Server.
func (s *ClassicNameServer) IsDisableCache() bool {
	return s.cacheController.disableCache
}

// RequestsCleanup clears expired items from cache
func (s *ClassicNameServer) RequestsCleanup() error {
	now := time.Now()
	s.Lock()
	defer s.Unlock()

	if len(s.requests) == 0 {
		return errors.New(s.Name(), " nothing to do. stopping...")
	}

	for id, req := range s.requests {
		if req.expire.Before(now) {
			delete(s.requests, id)
		}
	}

	if len(s.requests) == 0 {
		s.requests = make(map[uint16]*udpDnsRequest)
	}

	return nil
}

func (s *ClassicNameServer) readResponses() {
	defer s.reader.Done()
	for {
		ctx, _, mb, err := s.udpServer.ReadBatch()
		if err != nil {
			return
		}
		for _, payload := range mb {
			s.handleResponse(ctx, payload)
		}
	}
}

func (s *ClassicNameServer) handleResponse(ctx context.Context, payload *buf.Buffer) {
	ipRec, err := parseResponse(payload.Bytes())
	payload.Release()
	if err != nil {
		errors.LogErrorInner(ctx, err, s.Name(), " fail to parse responded DNS udp")
		return
	}

	s.Lock()
	id := ipRec.ReqID
	req, ok := s.requests[id]
	if ok {
		// remove the pending request
		delete(s.requests, id)
	}
	s.Unlock()
	if !ok {
		errors.LogErrorInner(ctx, err, s.Name(), " cannot find the pending request")
		return
	}

	// if truncated, retry with EDNS0 option(udp payload size: 1350)
	if ipRec.RawHeader.Truncated {
		// if already has EDNS0 option, no need to retry
		if len(req.msg.Additionals) == 0 {
			// copy necessary meta data from original request
			// and add EDNS0 option
			opt := new(dnsmessage.Resource)
			common.Must(opt.Header.SetEDNS0(1350, 0xfe00, true))
			opt.Body = &dnsmessage.OPTResource{}
			newMsg := *req.msg
			newReq := *req
			newMsg.Additionals = append(newMsg.Additionals, *opt)
			newMsg.ID = s.newReqID()
			newReq.msg = &newMsg
			if err := s.send(&newReq); err != nil {
				errors.LogErrorInner(ctx, err, "failed to retry truncated DNS response")
			}
			return
		}
	}

	s.cacheController.updateRecord(&req.dnsRequest, ipRec)
}

func (s *ClassicNameServer) newReqID() uint16 {
	return uint16(atomic.AddUint32(&s.reqID, 1))
}

func (s *ClassicNameServer) send(req *udpDnsRequest) error {
	b, err := dns.PackMessage(req.msg)
	if err != nil {
		return err
	}
	s.Lock()
	if s.requests == nil {
		s.Unlock()
		b.Release()
		return io.ErrClosedPipe
	}
	// A partially constructed DNS instance must not own a running receiver.
	if !s.reading {
		s.reading = true
		s.reader.Add(1)
		go s.readResponses()
	}
	id := req.msg.ID
	req.expire = time.Now().Add(8 * time.Second)
	s.requests[id] = req
	common.Must(s.requestsCleanup.Start())
	s.Unlock()
	err = s.udpServer.Dispatch(toDnsContext(req.ctx, s.address.String()), *s.address, b)
	if err != nil {
		s.Lock()
		if s.requests[id] == req {
			delete(s.requests, id)
		}
		s.Unlock()
	}
	return err
}

// getCacheController implements CachedNameserver.
func (s *ClassicNameServer) getCacheController() *CacheController {
	return s.cacheController
}

// sendQuery implements CachedNameserver.
func (s *ClassicNameServer) sendQuery(ctx context.Context, noResponseErrCh chan<- error, fqdn string, option dns_feature.IPOption) {
	errors.LogInfo(ctx, s.Name(), " querying DNS for: ", fqdn)

	reqs, err := buildReqMsgs(fqdn, option, s.newReqID, genEDNS0Options(s.clientIP, 0))
	if err != nil {
		errors.LogErrorInner(ctx, err, "failed to build dns query for ", fqdn)
		if noResponseErrCh != nil {
			if option.IPv4Enable {
				noResponseErrCh <- err
			}
			if option.IPv6Enable {
				noResponseErrCh <- err
			}
		}
		return
	}

	for _, req := range reqs {
		if err := s.send(&udpDnsRequest{dnsRequest: *req, ctx: ctx}); err != nil {
			errors.LogErrorInner(ctx, err, "failed to send DNS query")
			if noResponseErrCh != nil {
				noResponseErrCh <- err
			}
		}
	}
}

// QueryIP implements Server.
func (s *ClassicNameServer) QueryIP(ctx context.Context, domain string, option dns_feature.IPOption) ([]net.IP, uint32, error) {
	return queryIP(ctx, s, domain, option)
}
