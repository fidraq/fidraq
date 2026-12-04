package payments

import "context"

type GatewayService interface {
	Create(ctx context.Context, r CreateGatewayRequest) (*Gateway, error)
	Get(ctx context.Context, r GetGatewayRequest) (*Gateway, error)
	List(ctx context.Context, r ListGatewaysRequest) ([]Gateway, error)
	Update(ctx context.Context, r UpdateGatewayRequest) (*Gateway, error)
	Activate(ctx context.Context, r ActivateGatewayRequest) (*Gateway, error)
	Deactivate(ctx context.Context, r DeactivateGatewayRequest) (*Gateway, error)
	Delete(ctx context.Context, r DeleteGatewayRequest) error
	RefreshCapabilities(ctx context.Context, r RefreshCapabilitiesRequest) (*Gateway, error)
}

var _ GatewayService = (*Gateways)(nil)
