package service

import (
	"context"
	"example.org/resources/contracts"
	"example.org/resources/internal/modules/count"
	"example.org/resources/internal/storages/db_sql"
	"example.org/resources/internal/storages/memory"
	"github.com/v-grabko1999/seagull-rpc/rpc"
)

type Both struct{}

var _ = rpc.NewNode[Both]("both")

type Left struct {
	Both
	counter *count.Module
}
type Right struct {
	Both
	counter *count.Module
}

// One SQLite counter per process, one ordinary Go counter per service.
type Factory struct{ total *dbsql.Counter }

func NewFactory(string) *Factory { return &Factory{} }

func (f *Factory) counter(ctx context.Context) (*count.Module, error) {
	if f.total == nil {
		total, err := dbsql.NewCounter(ctx)
		if err != nil {
			return nil, err
		}
		f.total = total
	}
	return count.New(&memory.Counter{}, f.total), nil
}
func (f *Factory) Left(ctx context.Context) (*Left, error) {
	counter, err := f.counter(ctx)
	if err != nil {
		return nil, err
	}
	return &Left{counter: counter}, nil
}
func (f *Factory) Right(ctx context.Context) (*Right, error) {
	counter, err := f.counter(ctx)
	if err != nil {
		return nil, err
	}
	return &Right{counter: counter}, nil
}
func (f *Factory) Close() error {
	if f.total != nil {
		return f.total.Close()
	}
	return nil
}

func (s *Left) Next(r rpc.Request, _ *contracts.In, out *contracts.Out) error {
	value, err := s.counter.Advance(r)
	out.Value = value
	return err
}
func (s *Right) Next(r rpc.Request, _ *contracts.In, out *contracts.Out) error {
	value, err := s.counter.Advance(r)
	out.Value = value
	return err
}
