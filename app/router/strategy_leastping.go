package router

import (
	"context"
	"slices"

	"github.com/xtls/xray-core/app/observatory"
	"github.com/xtls/xray-core/common/errors"
)

type LeastPingStrategy struct {
	ctx         context.Context
	observatory observatory.Observatory
}

func (l *LeastPingStrategy) GetPrincipleTarget(strings []string) []string {
	return []string{l.PickOutbound(strings)}
}

func (l *LeastPingStrategy) PickOutbound(candidates []string) string {
	if l.observatory == nil {
		errors.LogError(l.ctx, "observer is nil")
		return ""
	}
	leastPing := int64(99999999)
	selected := ""
	for _, v := range l.observatory.GetObservation().Status {
		if v.Alive && v.Delay < leastPing && slices.Contains(candidates, v.OutboundTag) {
			selected, leastPing = v.OutboundTag, v.Delay
		}
	}
	return selected
}
