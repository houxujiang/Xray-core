package core

import (
	"bytes"
	"context"
	"io"
	"sync/atomic"
	"time"

	"github.com/xtls/xray-core/app/dispatcher"
	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/net/cnc"
	xruntime "github.com/xtls/xray-core/core/runtime"
)

// StartInstance starts a new Xray instance with given serialized config.
// Supported formats include protobuf, JSON, TOML, and YAML.
//
// xray:api:stable
func StartInstance(configFormat string, configBytes []byte) (*Instance, error) {
	config, err := LoadConfig(configFormat, bytes.NewReader(configBytes))
	if err != nil {
		return nil, err
	}
	instance, err := New(config)
	if err != nil {
		return nil, err
	}
	if err := instance.Start(); err != nil {
		return nil, err
	}
	return instance, nil
}

// Dial provides an easy way for upstream caller to create net.Conn through Xray.
// It dispatches the request to the given destination by the given Xray instance.
// Since it is under a proxy context, the LocalAddr() and RemoteAddr() in returned net.Conn
// will not show real addresses being used for communication.
//
// xray:api:stable
func Dial(ctx context.Context, v *Instance, dest net.Destination) (net.Conn, error) {
	ctx = xruntime.ContextWithInstance(ctx, v)

	dispatcher := v.Dispatcher
	if dispatcher == nil {
		return nil, errors.New("dispatcher is not configured")
	}

	r, err := dispatcher.Dispatch(ctx, dest)
	if err != nil {
		return nil, err
	}
	var readerOpt cnc.ConnectionOption
	if dest.Network == net.Network_TCP {
		readerOpt = cnc.ConnectionOutputMulti(r.Reader)
	} else {
		readerOpt = cnc.ConnectionOutputMultiUDP(r.Reader)
	}
	return cnc.NewConnection(cnc.ConnectionInputMulti(r.Writer), readerOpt), nil
}

// DialUDP provides a way to exchange UDP packets through Xray instance to remote servers.
// Since it is under a proxy context, the LocalAddr() in returned PacketConn will not show the real address.
//
// TODO: SetDeadline() / SetReadDeadline() / SetWriteDeadline() are not implemented.
//
// xray:api:beta
func DialUDP(ctx context.Context, v *Instance) (net.PacketConn, error) {
	ctx = xruntime.ContextWithInstance(ctx, v)

	dispatcher := v.Dispatcher
	if dispatcher == nil {
		return nil, errors.New("dispatcher is not configured")
	}
	c := &udpPacketConn{
		ctx:        ctx,
		dispatcher: dispatcher.NewUDPDispatcher(),
		packets:    make(chan *buf.Buffer, 16),
	}
	c.stop = context.AfterFunc(ctx, c.shutdown)
	return c, nil
}

type udpPacketConn struct {
	dispatcher    *dispatcher.UDPDispatcher
	ctx           context.Context
	stop          func() bool
	packets       chan *buf.Buffer
	readerClaimed atomic.Bool
}

// PacketConn alone needs a bounded queue: ReadFrom can have multiple readers,
// and a slow reader must not block the outbound.
func (c *udpPacketConn) readResponses() {
	defer close(c.packets)
	for {
		_, dest, mb, err := c.dispatcher.ReadBatch()
		if err != nil {
			return
		}
		for _, b := range mb {
			if b.UDP == nil {
				b.UDP = &dest
			}
			select {
			case c.packets <- b:
			default:
				b.Release()
			}
		}
	}
}

func (c *udpPacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	packet, ok := <-c.packets
	if !ok {
		return 0, nil, io.EOF
	}
	defer packet.Release()
	return copy(p, packet.Bytes()), &net.UDPAddr{
		IP:   packet.UDP.Address.IP(),
		Port: int(packet.UDP.Port),
	}, nil
}

func (c *udpPacketConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	if c.ctx.Err() != nil {
		return 0, io.ErrClosedPipe
	}
	buffer := buf.New()
	raw := buffer.Extend(buf.Size)
	n := copy(raw, p)
	buffer.Resize(0, int32(n))

	destination := net.DestinationFromAddr(addr)
	buffer.UDP = &destination
	if err := c.dispatcher.Dispatch(c.ctx, destination, buffer); err != nil {
		return 0, err
	}
	if c.readerClaimed.CompareAndSwap(false, true) {
		go c.readResponses()
	}
	return n, nil
}

func (c *udpPacketConn) shutdown() {
	c.dispatcher.Close()
	// If Close won the race with the first write, no reader will close the queue.
	if c.readerClaimed.CompareAndSwap(false, true) {
		close(c.packets)
		return
	}
	for b := range c.packets {
		b.Release()
	}
}

func (c *udpPacketConn) Close() error {
	c.stop()
	c.shutdown()
	return nil
}

func (c *udpPacketConn) LocalAddr() net.Addr {
	return &net.UDPAddr{
		IP:   []byte{0, 0, 0, 0},
		Port: 0,
	}
}

func (c *udpPacketConn) SetDeadline(time.Time) error      { return nil }
func (c *udpPacketConn) SetReadDeadline(time.Time) error  { return nil }
func (c *udpPacketConn) SetWriteDeadline(time.Time) error { return nil }
