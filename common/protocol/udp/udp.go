package udp

import (
	"context"

	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/common/errors"
)

// WriteDatagrams writes independent responses. A failed datagram does not
// invalidate its siblings, but cancellation retires the whole remaining batch.
func WriteDatagrams(ctx context.Context, writer buf.Writer, mb buf.MultiBuffer) {
	for i := range mb {
		if ctx.Err() != nil {
			buf.ReleaseMulti(mb[i:])
			return
		}
		if err := writer.WriteMultiBuffer(mb[i : i+1]); err != nil {
			errors.LogWarningInner(ctx, err, "failed to write UDP response")
		}
	}
}
