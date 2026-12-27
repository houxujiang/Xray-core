package dispatcher_test

import (
	"context"
	"io"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/testing/dispatchtest"
)

type echoOutbound struct {
	dispatchtest.Handler
	calls atomic.Int32
}

func (o *echoOutbound) Dispatch(_ context.Context, link *buf.Link) {
	o.calls.Add(1)
	_ = buf.Copy(link.Reader, link.Writer)
}

func TestSameDestinationDispatching(t *testing.T) {
	out := new(echoOutbound)
	d := dispatchtest.New(t, out).NewUDPDispatcher()
	defer d.Close()
	dest := net.UDPDestination(net.LocalHostIP, 53)
	for i := 0; i < 6; i++ {
		if err := d.Dispatch(t.Context(), dest, buf.FromBytes([]byte("abcd"))); err != nil {
			t.Fatal(err)
		}
		_, source, mb, err := d.ReadBatch()
		if err != nil {
			t.Fatal(err)
		}
		if len(mb) != 1 || string(mb[0].Bytes()) != "abcd" || source != dest {
			buf.ReleaseMulti(mb)
			t.Fatal("invalid UDP echo")
		}
		buf.ReleaseMulti(mb)
	}
	if calls := out.calls.Load(); calls != 1 {
		t.Fatalf("opened %d links, want one", calls)
	}
}

func TestCloseUDPWithUnreadResponse(t *testing.T) {
	d := dispatchtest.New(t, new(echoOutbound)).NewUDPDispatcher()
	dest := net.UDPDestination(net.LocalHostIP, 53)
	if err := d.Dispatch(t.Context(), dest, buf.FromBytes([]byte("unread"))); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := d.ReadBatch(); err != io.EOF {
		t.Fatal("response after Close")
	}
	if err := d.Dispatch(t.Context(), dest, buf.New()); err == nil {
		t.Fatal("dispatch after Close")
	}
}

func TestUDPReadAcrossLinks(t *testing.T) {
	out := new(echoOutbound)
	d := dispatchtest.New(t, out).NewUDPDispatcher()
	defer d.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := net.UDPDestination(net.LocalHostIP, 53)
	second := net.UDPDestination(net.LocalHostIP, 5353)
	if err := d.Dispatch(ctx, first, buf.FromBytes([]byte("one"))); err != nil {
		t.Fatal(err)
	}
	initial, _, mb, err := d.ReadBatch()
	buf.ReleaseMulti(mb)
	if err != nil {
		t.Fatal(err)
	}

	cancel()
	if err := d.Dispatch(t.Context(), second, buf.FromBytes([]byte("two"))); err != nil {
		t.Fatal(err)
	}
	next, dest, mb, err := d.ReadBatch()
	defer buf.ReleaseMulti(mb)
	if err != nil || dest != second || next == initial || next.Err() != nil || len(mb) != 1 || string(mb[0].Bytes()) != "two" {
		t.Fatalf("read from replacement link: %v, %v, %v", dest, mb, err)
	}
	if got := out.calls.Load(); got != 2 {
		t.Fatalf("opened %d links, want two", got)
	}
}

func TestCloseUDPBeforeFirstDispatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := dispatchtest.New(t, new(echoOutbound)).NewUDPDispatcher()
		go func() {
			if _, _, _, err := d.ReadBatch(); err != io.EOF {
				t.Errorf("ReadBatch returned %v, want EOF", err)
			}
		}()
		synctest.Wait()
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
	})
}

type sessionOutbound struct {
	dispatchtest.Handler
	contexts chan context.Context
}

func (o *sessionOutbound) Dispatch(ctx context.Context, link *buf.Link) {
	o.contexts <- ctx
	<-ctx.Done()
}

func TestUDPLinkOwnsRoutingState(t *testing.T) {
	out := &sessionOutbound{contexts: make(chan context.Context, 2)}
	d := dispatchtest.New(t, out).NewUDPDispatcher()
	defer d.Close()
	gateway := net.ParseAddress("192.0.2.3")
	original := &session.Outbound{Gateway: gateway}
	parent := session.ContextWithOutbounds(t.Context(), []*session.Outbound{{Tag: "prior"}, original})
	content := &session.Content{SkipDNSResolve: true, Attributes: map[string]string{"key": "original"}}
	parent = session.ContextWithContent(parent, content)
	first, cancel := context.WithCancel(parent)
	defer cancel()
	for i, ctx := range []context.Context{first, parent} {
		dest := net.UDPDestination(net.LocalHostIP, net.Port(53+i))
		if err := d.Dispatch(ctx, dest, buf.FromBytes([]byte("request"))); err != nil {
			t.Fatal(err)
		}
		var active context.Context
		select {
		case active = <-out.contexts:
		case <-time.After(3 * time.Second):
			t.Fatal("no UDP dispatch")
		}
		chain := session.OutboundsFromContext(active)
		if len(chain) != 2 || chain[0].Tag != "prior" || chain[1] == original || chain[1].Gateway != gateway || chain[1].Target != dest || original.Tag != "" {
			t.Fatal("link did not isolate its outbound state")
		}
		c := session.ContentFromContext(active)
		if c == content || !c.SkipDNSResolve || c.Attributes["key"] != "original" {
			t.Fatal("link inherited mutable content")
		}
		c.SetAttribute("key", "changed")
		if content.Attributes["key"] != "original" {
			t.Fatal("link modified parent attributes")
		}
		cancel()
	}
}

func TestCancelledUDPDispatch(t *testing.T) {
	out := new(echoOutbound)
	d := dispatchtest.New(t, out).NewUDPDispatcher()
	defer d.Close()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	dest := net.UDPDestination(net.LocalHostIP, 53)
	for range 2 {
		if err := d.Dispatch(ctx, dest, buf.FromBytes([]byte("cancelled"))); err != context.Canceled {
			t.Fatalf("cancelled request: %v", err)
		}
		if err := d.Dispatch(t.Context(), dest, buf.FromBytes([]byte("live"))); err != nil {
			t.Fatal(err)
		}
		_, _, mb, err := d.ReadBatch()
		if err != nil {
			t.Fatal(err)
		}
		if len(mb) != 1 || string(mb[0].Bytes()) != "live" {
			t.Error("unexpected datagram")
		}
		buf.ReleaseMulti(mb)
	}
	if n := out.calls.Load(); n != 1 {
		t.Fatalf("opened %d links, want 1", n)
	}
}
