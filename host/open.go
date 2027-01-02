package host

import (
	"context"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/lead"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/host/work"
)

func whole(f *factory.Factory, err error) (*Factory, error) {
	if err != nil {
		return nil, err
	}
	return Around(f), nil
}

func Around(f *factory.Factory) *Factory {
	return &Factory{Factory: &lead.Factory{Factory: &share.Factory{Factory: &work.Factory{Factory: f}}}}
}

func Look(ctx context.Context, root, exports string) (*Factory, error) {
	return whole(factory.Look(ctx, root, exports))
}

func Open(root string) (*Factory, error) { return whole(factory.Open(root)) }

func OpenInTurn(ctx context.Context, root string) (*Factory, error) {
	return whole(factory.OpenInTurn(ctx, root))
}

func Read(root string, by *factory.Opener) (*Factory, error) { return whole(factory.Read(root, by)) }

func Record(root string, by *factory.Opener) (*Factory, error) {
	return whole(factory.Record(root, by))
}

func ToServe(root string, by *factory.Opener) (*Factory, error) {
	return whole(factory.ToServe(root, by))
}
