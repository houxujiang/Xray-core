package router

import (
	"time"

	"github.com/xtls/xray-core/app/dns/luadns"
	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/common/geodata"
	"github.com/xtls/xray-core/common/log"
	xlua "github.com/xtls/xray-core/common/lua"
	lua "github.com/yuin/gopher-lua"
)

const scriptExecutionTimeout = 6 * time.Second

type scriptEngine struct {
	program *xlua.Program
	pool    *xlua.Pool
}

func newScriptEngine(script string) (*scriptEngine, error) {
	program, err := xlua.Compile(script)
	if err != nil {
		return nil, err
	}
	return &scriptEngine{program: program}, nil
}

func (e *scriptEngine) start(router *Router) error {
	pool, err := xlua.NewPool(router.ctx, scriptExecutionTimeout, e.program.NewStateFactory(
		scriptExecutionTimeout*20,
		256,
		func(L *lua.LState) {
			geodata.RegisterLua(L)
			log.RegisterLua(L)
			router.RegisterLua(L)
			servers, _ := router.dns.(luadns.Servers)
			luadns.Register(L, router.dns, servers)
		},
		func(L *lua.LState) error {
			if L.GetGlobal("HandleRoute").Type() != lua.LTFunction {
				return errors.New("routing script must define HandleRoute(...)")
			}
			return nil
		}))
	if err != nil {
		return err
	}

	e.pool = pool
	errors.LogInfo(router.ctx, "routing script initialized")
	return nil
}

func (e *scriptEngine) close() {
	if e.pool != nil {
		e.pool.Close()
	}
}

func (e *scriptEngine) pickRoute(ctx *Context) (Route, error) {
	var outboundTag, ruleTag string
	var routeErr error

	if err := e.pool.WithState(nil, 0, func(L *lua.LState) error {
		if err := callLuaRoute(L, ctx); err != nil {
			return err
		}
		outboundTag, ruleTag, routeErr = readLuaRouteResult(L)
		return nil
	}); err != nil {
		return Route{}, err
	}

	if routeErr != nil {
		return Route{}, routeErr
	}
	if outboundTag == "" {
		return Route{}, common.ErrNoClue
	}

	return Route{Context: ctx, OutboundTag: outboundTag, RuleTag: ruleTag}, nil
}
