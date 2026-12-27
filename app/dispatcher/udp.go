package dispatcher

import (
	"context"
	goerrors "errors"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/signal"
	"github.com/xtls/xray-core/transport/internet"
)

// UDPResponse carries the request context of the link that received the datagram.
type UDPResponse struct {
	Ctx     context.Context
	Payload *buf.Buffer
	Source  net.Destination
}

type udpConnEntry struct {
	link   *buf.Link
	timer  *signal.ActivityTimer
	cancel context.CancelFunc
	closed atomic.Bool
}

func (c *udpConnEntry) Close() error {
	c.timer.SetTimeout(0)
	return nil
}

func (c *udpConnEntry) terminate() {
	if c.closed.Swap(true) {
		panic("terminate called more than once")
	}
	c.cancel()
	common.Interrupt(c.link.Reader)
	common.Interrupt(c.link.Writer)
}

// UDPDispatcher reuses one link until it expires. The caller owns response buffers.
type UDPDispatcher struct {
	mu         sync.Mutex
	conn       *udpConnEntry
	dispatcher *Dispatcher
	local      bool
	responses  chan UDPResponse
	readers    sync.WaitGroup
	closed     bool
}

// NewUDPDispatcher delivers responses synchronously when queueSize is zero.
// PacketConn uses a bounded queue and drops datagrams when its reader falls behind.
func (d *Dispatcher) NewUDPDispatcher(queueSize int) *UDPDispatcher {
	return &UDPDispatcher{dispatcher: d, responses: make(chan UDPResponse, queueSize)}
}

func NewLocalUDPDispatcher() *UDPDispatcher {
	return &UDPDispatcher{local: true, responses: make(chan UDPResponse)}
}

func (v *UDPDispatcher) Responses() <-chan UDPResponse { return v.responses }

// Close closes the active dispatched link and prevents new ones from being created.
func (v *UDPDispatcher) Close() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return nil
	}
	v.closed = true
	if v.conn != nil {
		v.conn.Close()
		v.conn = nil
	}
	v.readers.Wait()
	close(v.responses)
	for packet := range v.responses {
		packet.Payload.Release()
	}
	return nil
}

func (v *UDPDispatcher) open(ctx context.Context, dest net.Destination) (*buf.Link, error) {
	if !v.local {
		if v.dispatcher == nil {
			return nil, errors.New("remote UDP requires a dispatcher")
		}
		return v.dispatcher.Dispatch(ctx, dest)
	}
	conn, err := internet.DialSystem(ctx, dest, nil)
	if err != nil {
		return nil, err
	}
	return &buf.Link{
		Reader: &struct {
			buf.Reader
			io.Closer
		}{buf.NewPacketReader(conn), conn},
		Writer: buf.NewWriter(conn),
	}, nil
}

func (v *UDPDispatcher) getLink(ctx context.Context, dest net.Destination) (*udpConnEntry, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.closed {
		return nil, io.ErrClosedPipe
	}

	if v.conn != nil && !v.conn.closed.Load() {
		return v.conn, nil
	}

	errors.LogInfo(ctx, "establishing new connection for ", dest)

	ctx, cancel := context.WithCancel(ctx)

	link, err := v.open(ctx, dest)
	if err != nil {
		cancel()
		return nil, errors.New("failed to dispatch request to ", dest).Base(err)
	}

	entry := &udpConnEntry{
		link:   link,
		cancel: cancel,
	}

	entry.timer = signal.CancelAfterInactivity(ctx, entry.terminate, time.Minute)
	v.conn = entry
	v.readers.Add(1)
	go v.readResponses(ctx, entry, dest)
	return entry, nil
}

func (v *UDPDispatcher) Dispatch(ctx context.Context, destination net.Destination, payload *buf.Buffer) error {
	// TODO: Add user to destString
	errors.LogDebug(ctx, "dispatch request to: ", destination)

	conn, err := v.getLink(ctx, destination)
	if err != nil {
		payload.Release()
		errors.LogInfoInner(ctx, err, "failed to get inbound")
		return err
	}
	if err := conn.link.Writer.WriteMultiBuffer(buf.MultiBuffer{payload}); err != nil {
		errors.LogInfoInner(ctx, err, "failed to write UDP payload")
		conn.Close()
		return err
	}
	return nil
}

func (v *UDPDispatcher) readResponses(ctx context.Context, conn *udpConnEntry, dest net.Destination) {
	defer v.readers.Done()
	defer conn.Close()

	input := conn.link.Reader
	timer := conn.timer

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		mb, err := input.ReadMultiBuffer()
		if err != nil {
			buf.ReleaseMulti(mb)
			if conn.closed.Load() {
				errors.LogDebugInner(ctx, err, "UDP input closed locally")
			} else if !goerrors.Is(err, io.EOF) {
				errors.LogInfoInner(ctx, err, "failed to handle UDP input")
			}
			return
		}
		timer.Update()
		for i, b := range mb {
			source := dest
			if b.UDP != nil {
				source = *b.UDP
			}
			packet := UDPResponse{Ctx: ctx, Payload: b, Source: source}
			if cap(v.responses) > 0 {
				select {
				case v.responses <- packet:
				default:
					b.Release()
				}
				continue
			}
			select {
			case v.responses <- packet:
			case <-ctx.Done():
				buf.ReleaseMulti(mb[i:])
				return
			}
		}
	}
}
