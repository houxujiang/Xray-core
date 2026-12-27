package dispatcher_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/common/net"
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
	d := dispatchtest.New(t, out).NewUDPDispatcher(0)
	defer d.Close()
	dest := net.UDPDestination(net.LocalHostIP, 53)
	for i := 0; i < 6; i++ {
		if err := d.Dispatch(t.Context(), dest, buf.FromBytes([]byte("abcd"))); err != nil {
			t.Fatal(err)
		}
		select {
		case packet := <-d.Responses():
			got := string(packet.Payload.Bytes())
			packet.Payload.Release()
			if got != "abcd" || packet.Source != dest {
				t.Fatalf("response %q from %v", got, packet.Source)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("missing UDP response")
		}
	}
	if calls := out.calls.Load(); calls != 1 {
		t.Fatalf("opened %d links, want one", calls)
	}
}

func TestCloseUDPWithUnreadResponse(t *testing.T) {
	d := dispatchtest.New(t, new(echoOutbound)).NewUDPDispatcher(0)
	dest := net.UDPDestination(net.LocalHostIP, 53)
	if err := d.Dispatch(t.Context(), dest, buf.FromBytes([]byte("unread"))); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if _, ok := <-d.Responses(); ok {
		t.Fatal("response after Close")
	}
	if err := d.Dispatch(t.Context(), dest, buf.New()); err == nil {
		t.Fatal("dispatch after Close")
	}
}
