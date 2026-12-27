package dispatcher

import (
	"context"
	goerrors "errors"
	"io"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/common/signal"
	"github.com/xtls/xray-core/transport/internet"
)

type udpConnEntry struct {
	link   *buf.Link
	timer  *signal.ActivityTimer
	cancel context.CancelFunc
	ctx    context.Context
	dest   net.Destination
}

func (c *udpConnEntry) Close() error {
	c.timer.SetTimeout(0)
	return nil
}

func (c *udpConnEntry) terminate() {
	c.cancel()
	common.Interrupt(c.link.Reader)
	common.Interrupt(c.link.Writer)
}

// UDPDispatcher reuses one link at a time. Its single reader follows link
// replacements until Close interrupts the active link and wakes any waiter.
type UDPDispatcher struct {
	mu         sync.Mutex
	ready      sync.Cond
	conn       *udpConnEntry
	dispatcher *Dispatcher
	local      bool
	closed     bool
}

func (d *Dispatcher) NewUDPDispatcher() *UDPDispatcher {
	v := &UDPDispatcher{dispatcher: d}
	v.ready.L = &v.mu
	return v
}

func NewLocalUDPDispatcher() *UDPDispatcher {
	v := &UDPDispatcher{local: true}
	v.ready.L = &v.mu
	return v
}

func (v *UDPDispatcher) Close() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.closed = true
	if v.conn != nil {
		v.conn.Close()
		v.conn = nil
	}
	v.ready.Broadcast()
	return nil
}

func (v *UDPDispatcher) open(ctx context.Context, dest net.Destination) (*buf.Link, error) {
	if !v.local {
		if v.dispatcher == nil {
			return nil, errors.New("remote UDP requires a dispatcher")
		}
		// Dispatch mutates the active hop and sniffing results asynchronously.
		// A replacement link can start before the old outbound has returned.
		if chain := session.OutboundsFromContext(ctx); len(chain) > 0 {
			chain = slices.Clone(chain)
			last := len(chain) - 1
			hop := *chain[last]
			chain[last] = &hop
			ctx = session.ContextWithOutbounds(ctx, chain)
		}
		if content := session.ContentFromContext(ctx); content != nil {
			c := *content
			c.Attributes = maps.Clone(content.Attributes)
			ctx = session.ContextWithContent(ctx, &c)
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

// Both senders and the reader retire an expired link before reusing the
// session. The caller holds mu; an old reader never clears a newer link.
func (v *UDPDispatcher) activeLinkLocked() *udpConnEntry {
	if v.conn != nil && v.conn.ctx.Err() != nil {
		v.conn.Close()
		v.conn = nil
	}
	return v.conn
}

func (v *UDPDispatcher) getLink(ctx context.Context, dest net.Destination) (*udpConnEntry, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.closed {
		return nil, io.ErrClosedPipe
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if conn := v.activeLinkLocked(); conn != nil {
		return conn, nil
	}

	errors.LogInfo(ctx, "establishing new connection for ", dest)

	ctx, cancel := context.WithCancel(ctx)

	link, err := v.open(ctx, dest)
	if err != nil {
		cancel()
		return nil, errors.New("failed to dispatch request to ", dest).Base(err)
	}

	entry := &udpConnEntry{
		ctx:    ctx,
		dest:   dest,
		link:   link,
		cancel: cancel,
	}

	if err := ctx.Err(); err != nil {
		entry.terminate()
		return nil, err
	}
	entry.timer = signal.CancelAfterInactivity(ctx, entry.terminate, time.Minute)
	v.conn = entry
	v.ready.Signal()
	return entry, nil
}

func (v *UDPDispatcher) Dispatch(ctx context.Context, destination net.Destination, payload *buf.Buffer) error {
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

// ReadBatch returns the context and default source of the link that received
// the batch. The caller owns all buffers. Only closing the dispatcher ends the
// session; a read error retires just that link until the next Dispatch.
func (v *UDPDispatcher) ReadBatch() (context.Context, net.Destination, buf.MultiBuffer, error) {
	for {
		v.mu.Lock()
		for !v.closed && v.activeLinkLocked() == nil {
			v.ready.Wait()
		}
		conn := v.conn
		v.mu.Unlock()
		if conn == nil {
			return nil, net.Destination{}, nil, io.EOF
		}

		mb, err := conn.link.Reader.ReadMultiBuffer()
		if err == nil && conn.ctx.Err() == nil {
			conn.timer.Update()
			return conn.ctx, conn.dest, mb, nil
		}
		buf.ReleaseMulti(mb)
		if err != nil && conn.ctx.Err() == nil && !goerrors.Is(err, io.EOF) {
			errors.LogInfoInner(conn.ctx, err, "failed to handle UDP input")
		}
		conn.Close()
	}
}
