package udp_test

import (
	"context"
	"testing"

	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/common/protocol/udp"
)

type cancelWriter struct {
	cancel  context.CancelFunc
	written int
}

func (w *cancelWriter) WriteMultiBuffer(mb buf.MultiBuffer) error {
	w.written += len(mb)
	buf.ReleaseMulti(mb)
	w.cancel()
	return nil
}

func TestCancelDuringBatch(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w := &cancelWriter{cancel: cancel}
	mb := buf.MultiBuffer{buf.New(), buf.New(), buf.New()}
	udp.WriteDatagrams(ctx, w, mb)
	if w.written != 1 {
		t.Fatalf("wrote %d datagrams, want only the in-flight one", w.written)
	}
	for _, b := range mb {
		if b != nil {
			t.Fatal("unreleased datagram")
		}
	}
}
