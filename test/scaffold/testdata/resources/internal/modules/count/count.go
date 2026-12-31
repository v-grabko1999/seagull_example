package count

import (
	"context"
	"fmt"
)

type Counter interface {
	Next(context.Context) (int, error)
}

type Module struct {
	local, total Counter
}

func New(local, total Counter) *Module { return &Module{local: local, total: total} }

func (m *Module) Advance(ctx context.Context) (string, error) {
	n, err := m.local.Next(ctx)
	if err != nil {
		return "", err
	}
	total, err := m.total.Next(ctx)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d/%d", n, total), nil
}
