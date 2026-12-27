package command

import (
	"context"

	"github.com/xtls/xray-core/app/commander"
	"github.com/xtls/xray-core/app/observatory"
	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/core/runtime"
	"google.golang.org/grpc"
)

type service struct {
	UnimplementedObservatoryServiceServer

	observatory observatory.Observatory
}

func (s *service) GetOutboundStatus(ctx context.Context, request *GetOutboundStatusRequest) (*GetOutboundStatusResponse, error) {
	return &GetOutboundStatusResponse{Status: s.observatory.GetObservation()}, nil
}

func (s *service) Register(server *grpc.Server) {
	RegisterObservatoryServiceServer(server, s)
}

func NewService(ctx context.Context, _ *Config) (commander.Service, error) {
	observer := runtime.MustFromContext(ctx).Observatory
	if observer == nil {
		return nil, errors.New("observatory service requires an observatory")
	}
	return &service{observatory: observer}, nil
}
