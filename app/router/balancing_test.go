package router

import (
	"testing"
	"time"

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

func TestLeastLoadDeviationCost(t *testing.T) {
	report := new(probeReport)
	report.Status = []*observatory.OutboundStatus{
		{OutboundTag: "standard", Alive: true, Delay: 5},
		{OutboundTag: "burst", Alive: true, Delay: 50, HealthPing: &observatory.HealthPingMeasurementResult{Deviation: int64(2 * time.Millisecond)}},
	}
	strategy := NewLeastLoadStrategy(&StrategyLeastLoadConfig{Costs: []*StrategyWeight{{Match: "standard", Value: 4}, {Match: "burst", Value: 9}}})
	strategy.observer = report
	nodes := strategy.getNodes([]string{"standard", "burst"})
	if len(nodes) != 2 {
		t.Fatalf("got %d nodes, want 2", len(nodes))
	}
	if nodes[0].Tag != "burst" || nodes[0].RTTDeviationCost != 6*time.Millisecond || nodes[1].RTTDeviationCost != 10*time.Millisecond {
		t.Fatalf("unexpected weighted deviations: %s=%v, %s=%v", nodes[0].Tag, nodes[0].RTTDeviationCost, nodes[1].Tag, nodes[1].RTTDeviationCost)
	}
}
