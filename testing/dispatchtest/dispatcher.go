// Package dispatchtest routes traffic through a real dispatcher to a test outbound.
package dispatchtest

import (
	"context"
	"testing"

	"github.com/xtls/xray-core/app/dispatcher"
	"github.com/xtls/xray-core/app/outbound"
	"github.com/xtls/xray-core/app/policy"
)

type manager struct {
	outbound.Manager
	handler outbound.Handler
}

func (m manager) GetDefaultHandler() outbound.Handler { return m.handler }

type Handler struct{ outbound.Handler }

func (Handler) Tag() string { return "test" }

func New(t testing.TB, handler outbound.Handler) *dispatcher.Dispatcher {
	t.Helper()
	pm, err := policy.New(context.Background(), &policy.Config{})
	if err != nil {
		t.Fatal(err)
	}
	d := new(dispatcher.Dispatcher)
	d.Init(manager{handler: handler}, nil, pm, nil, nil)
	return d
}
