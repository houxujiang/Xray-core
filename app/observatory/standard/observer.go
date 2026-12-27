package standard

import (
	"context"
	"net"
	"net/http"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/xtls/xray-core/app/dispatcher"
	"github.com/xtls/xray-core/app/observatory"
	"github.com/xtls/xray-core/app/outbound"
	"github.com/xtls/xray-core/common/errors"
	v2net "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/common/utils"
	"github.com/xtls/xray-core/transport/internet/tagged"
)

type Observer struct {
	config *observatory.Config
	ctx    context.Context
	cancel context.CancelFunc

	statusLock sync.Mutex
	status     []*observatory.OutboundStatus

	ohm        outbound.Manager
	dispatcher *dispatcher.Dispatcher
}

func (o *Observer) GetObservation() *observatory.ObservationResult {
	o.statusLock.Lock()
	defer o.statusLock.Unlock()
	return &observatory.ObservationResult{Status: slices.Clone(o.status)}
}

func (o *Observer) Start() error {
	if o.config != nil && len(o.config.SubjectSelector) != 0 {
		go o.background()
	}
	return nil
}

func (o *Observer) Close() error {
	o.cancel()
	return nil
}

func (o *Observer) sleep(d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-o.ctx.Done():
		return false
	}
}

func (o *Observer) background() {
	for o.ctx.Err() == nil {
		outbounds := o.ohm.Select(o.config.SubjectSelector)

		o.clearRemovedOutbounds(outbounds)

		sleepTime := time.Second * 10
		if o.config.ProbeInterval != 0 {
			sleepTime = time.Duration(o.config.ProbeInterval)
		}

		if len(outbounds) == 0 {
			errors.LogWarning(o.ctx, "no outbound matches subjectSelector ", o.config.SubjectSelector)
			if !o.sleep(sleepTime) {
				return
			}
			continue
		}

		if !o.config.EnableConcurrency {
			sort.Strings(outbounds)
			for _, v := range outbounds {
				result := o.probe(v)
				o.updateStatusForResult(v, &result)
				if !o.sleep(sleepTime) {
					return
				}
			}
			continue
		}

		ch := make(chan struct{}, len(outbounds))

		for _, v := range outbounds {
			go func(v string) {
				result := o.probe(v)
				o.updateStatusForResult(v, &result)
				ch <- struct{}{}
			}(v)
		}

		for range outbounds {
			select {
			case <-ch:
			case <-o.ctx.Done():
				return
			}
		}
		if !o.sleep(sleepTime) {
			return
		}
	}
}

func (o *Observer) clearRemovedOutbounds(outbounds []string) {
	o.statusLock.Lock()
	defer o.statusLock.Unlock()
	if len(o.status) == 0 {
		return
	}
	var pruned []*observatory.OutboundStatus
	for _, status := range o.status {
		if slices.Contains(outbounds, status.OutboundTag) {
			pruned = append(pruned, status)
		}
	}
	o.status = pruned
}

func (o *Observer) probe(outbound string) observatory.ProbeResult {
	errorCollectorForRequest := newErrorCollector()
	probeCtx, cancel := context.WithTimeout(o.ctx, time.Second*5)
	defer cancel()

	httpTransport := http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network string, addr string) (net.Conn, error) {
			dest, err := v2net.ParseDestination(network + ":" + addr)
			if err != nil {
				return nil, errors.New("cannot understand address").Base(err)
			}
			conn, err := tagged.DialTaggedOutbound(ctx, o.dispatcher, dest, outbound)
			if err != nil {
				return nil, errors.New("cannot dial remote address ", dest).Base(err)
			}
			return conn, nil
		},
		TLSHandshakeTimeout: time.Second * 5,
	}
	httpClient := &http.Client{
		Transport: &httpTransport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Jar:     nil,
		Timeout: time.Second * 5,
	}
	probeURL := "https://www.google.com/generate_204"
	if o.config.ProbeUrl != "" {
		probeURL = o.config.ProbeUrl
	}
	trackedCtx := session.TrackedConnectionError(probeCtx, errorCollectorForRequest)
	startTime := time.Now()
	req, err := http.NewRequestWithContext(trackedCtx, http.MethodGet, probeURL, nil)
	if err == nil {
		utils.TryDefaultHeadersWith(req.Header, "nav")
		var response *http.Response
		response, err = httpClient.Do(req)
		if err != nil {
			err = errors.New("outbound failed to relay connection").Base(err)
		} else if response.Body != nil {
			response.Body.Close()
		}
	}
	GETTime := time.Since(startTime)
	if err != nil {
		errorMessage := "the outbound " + outbound + " is dead: GET request failed:" + err.Error() + "with outbound handler report underlying connection failed"
		errors.LogInfoInner(o.ctx, errorCollectorForRequest.UnderlyingError(), errorMessage)
		return observatory.ProbeResult{Alive: false, LastErrorReason: errorMessage}
	}
	errors.LogInfo(o.ctx, "the outbound ", outbound, " is alive:", GETTime.Seconds())
	return observatory.ProbeResult{Alive: true, Delay: GETTime.Milliseconds()}
}

func (o *Observer) updateStatusForResult(outbound string, result *observatory.ProbeResult) {
	o.statusLock.Lock()
	defer o.statusLock.Unlock()
	// Published status objects are immutable. Only replace the entry being probed.
	status := &observatory.OutboundStatus{
		OutboundTag: outbound, LastTryTime: time.Now().Unix(), Alive: result.Alive, Delay: result.Delay,
	}
	if result.Alive {
		status.LastSeenTime = status.LastTryTime
	} else {
		status.Delay = 99999999
		status.LastErrorReason = result.LastErrorReason
	}
	for i, previous := range o.status {
		if previous.OutboundTag == outbound {
			if !result.Alive {
				status.LastSeenTime = previous.LastSeenTime
			}
			o.status[i] = status
			return
		}
	}
	o.status = append(o.status, status)
}

func New(ctx context.Context, config *observatory.Config, outboundManager outbound.Manager, dispatcher *dispatcher.Dispatcher) *Observer {
	ctx, cancel := context.WithCancel(ctx)
	return &Observer{
		config:     config,
		ctx:        ctx,
		cancel:     cancel,
		ohm:        outboundManager,
		dispatcher: dispatcher,
	}
}
