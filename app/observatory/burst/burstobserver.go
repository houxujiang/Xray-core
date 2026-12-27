package burst

import (
	"context"

	"github.com/xtls/xray-core/app/dispatcher"
	"github.com/xtls/xray-core/app/observatory"
	"github.com/xtls/xray-core/app/outbound"
)

type Observer struct {
	selectors []string
	hp        *HealthPing
	ohm       outbound.Manager
}

func (o *Observer) GetObservation() *observatory.ObservationResult {
	o.hp.access.Lock()
	defer o.hp.access.Unlock()
	result := new(observatory.ObservationResult)
	for name, value := range o.hp.Results {
		stats := value.getStatistics()
		status := observatory.OutboundStatus{
			Alive:       stats.All != stats.Fail,
			Delay:       stats.Average.Milliseconds(),
			OutboundTag: name,
			HealthPing: &observatory.HealthPingMeasurementResult{
				All:       int64(stats.All),
				Fail:      int64(stats.Fail),
				Deviation: int64(stats.Deviation),
				Average:   int64(stats.Average),
				Max:       int64(stats.Max),
				Min:       int64(stats.Min),
			},
		}
		result.Status = append(result.Status, &status)
	}
	return result
}

func (o *Observer) Check(tags []string) {
	o.hp.Check(tags)
}

func (o *Observer) Start() error {
	if len(o.selectors) > 0 {
		o.hp.StartScheduler(o.ohm, o.selectors)
	}
	return nil
}

func (o *Observer) Close() error {
	o.hp.StopScheduler()
	return nil
}

func New(ctx context.Context, config *Config, outboundManager outbound.Manager, dispatcher *dispatcher.Dispatcher) *Observer {
	hp := NewHealthPing(ctx, dispatcher, config.PingConfig)
	return &Observer{
		selectors: config.SubjectSelector,
		ohm:       outboundManager,
		hp:        hp,
	}
}
