package router

import (
	"context"
	"sync"

	"github.com/xtls/xray-core/app/observatory"
	"github.com/xtls/xray-core/app/outbound"
	"github.com/xtls/xray-core/common/errors"
)

type BalancingStrategy interface {
	PickOutbound([]string) string
	GetPrincipleTarget([]string) []string
}

type RoundRobinStrategy struct {
	observatory observatory.Observatory
	mu          sync.Mutex
	index       int
}

func (s *RoundRobinStrategy) GetPrincipleTarget(strings []string) []string {
	return strings
}

// Unknown candidates stay eligible until the first probe.
func aliveCandidates(observer observatory.Observatory, tags []string) []string {
	if observer == nil {
		return tags
	}
	statuses := observer.GetObservation().Status
	alive := make(map[string]bool, len(statuses))
	for _, s := range statuses {
		alive[s.OutboundTag] = s.Alive
	}
	selected := make([]string, 0, len(tags))
	for _, tag := range tags {
		if ok, known := alive[tag]; !known || ok {
			selected = append(selected, tag)
		}
	}
	return selected
}

func (s *RoundRobinStrategy) PickOutbound(tags []string) string {
	tags = aliveCandidates(s.observatory, tags)
	n := len(tags)
	if n == 0 {
		// goes to fallbackTag
		return ""
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	tag := tags[s.index%n]
	s.index = (s.index + 1) % n
	return tag
}

type Balancer struct {
	selectors   []string
	strategy    BalancingStrategy
	ohm         outbound.Manager
	fallbackTag string

	override override
}

// PickOutbound picks the tag of a outbound
func (b *Balancer) PickOutbound() (string, error) {
	candidates, err := b.SelectOutbounds()
	if err != nil {
		if b.fallbackTag != "" {
			errors.LogInfo(context.Background(), "fallback to [", b.fallbackTag, "], due to error: ", err)
			return b.fallbackTag, nil
		}
		return "", err
	}
	var tag string
	if o := b.override.Get(); o != "" {
		tag = o
	} else {
		tag = b.strategy.PickOutbound(candidates)
	}
	if tag == "" {
		if b.fallbackTag != "" {
			errors.LogInfo(context.Background(), "fallback to [", b.fallbackTag, "], due to empty tag returned")
			return b.fallbackTag, nil
		}
		// will use default handler
		return "", errors.New("balancing strategy returns empty tag")
	}
	return tag, nil
}

// SelectOutbounds select outbounds with selectors of the Balancer
func (b *Balancer) SelectOutbounds() ([]string, error) {
	if b.ohm == nil {
		return nil, errors.New("outbound selector is unavailable")
	}
	return b.ohm.Select(b.selectors), nil
}

func (r *Router) GetPrincipleTarget(tag string) ([]string, error) {
	if b, ok := r.balancer(tag); ok {
		candidates, err := b.SelectOutbounds()
		if err != nil {
			return nil, errors.New("unable to select outbounds").Base(err)
		}
		return b.strategy.GetPrincipleTarget(candidates), nil

	}
	return nil, errors.New("cannot find tag")
}

func (r *Router) SetOverrideTarget(tag, target string) error {
	if b, ok := r.balancer(tag); ok {
		b.override.Put(target)
		return nil
	}
	return errors.New("cannot find tag")
}

func (r *Router) GetOverrideTarget(tag string) (string, error) {
	if b, ok := r.balancer(tag); ok {
		return b.override.Get(), nil
	}
	return "", errors.New("cannot find tag")
}

func (r *Router) balancer(tag string) (*Balancer, bool) {
	balancers := r.balancers.Load()
	if balancers == nil {
		return nil, false
	}
	balancer, ok := (*balancers)[tag]
	return balancer, ok
}
