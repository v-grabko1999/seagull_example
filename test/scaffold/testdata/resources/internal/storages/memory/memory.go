package memory

import (
	"context"
	"sync/atomic"
)

type Counter struct{ value atomic.Int64 }

func (c *Counter) Next(context.Context) (int, error) { return int(c.value.Add(1)), nil }
