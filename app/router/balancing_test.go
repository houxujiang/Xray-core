package router

import (
	"testing"

	"github.com/xtls/xray-core/app/observatory"
)

type probeReport struct{ observatory.ObservationResult }

func (p *probeReport) GetObservation() *observatory.ObservationResult { return &p.ObservationResult }

func TestBalancerObservations(t *testing.T) {
	report := new(probeReport)
	report.Status = []*observatory.OutboundStatus{
		{OutboundTag: "down"},
		{OutboundTag: "slow", Alive: true, Delay: 100},
		{OutboundTag: "fast", Alive: true, Delay: 10},
	}
	rr := &RoundRobinStrategy{observatory: report}
	for _, want := range []string{"slow", "unknown", "fast", "slow"} {
		if got := rr.PickOutbound([]string{"slow", "down", "unknown", "fast"}); got != want {
			t.Fatalf("round robin got %q, want %q", got, want)
		}
	}
	random := &RandomStrategy{observatory: report}
	if got := random.PickOutbound([]string{"down", "unknown"}); got != "unknown" {
		t.Fatalf("random got %q", got)
	}
	least := &LeastPingStrategy{observatory: report}
	if got := least.PickOutbound([]string{"slow", "unknown", "fast"}); got != "fast" {
		t.Fatalf("least ping got %q", got)
	}
	for _, strategy := range []BalancingStrategy{rr, random, least} {
		if got := strategy.PickOutbound([]string{"down"}); got != "" {
			t.Fatalf("%T returned unhealthy tag %q", strategy, got)
		}
	}
}
