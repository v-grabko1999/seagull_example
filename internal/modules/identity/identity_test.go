package identity

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/v-grabko1999/seagull_example/internal/modules/users"
)

type logins struct {
	current users.Login
}

func (db *logins) Lookup(_ context.Context, digest string) (users.Login, error) {
	if db.current.Digest != digest || !time.Now().Before(db.current.Expires) {
		return users.Login{}, users.ErrExpired
	}
	return db.current, nil
}

func TestConcurrentExchangeAndRevocation(t *testing.T) {
	ctx := t.Context()
	db := &logins{users.Login{Digest: users.Digest("device"), Name: "Member", Expires: time.Now().Add(time.Hour)}}
	id := New(db)
	if expires, err := id.Expiry(ctx, "device"); err != nil || !expires.Equal(db.current.Expires) {
		t.Fatal(expires, err)
	}
	if grant, err := id.Resolve(ctx, "device"); err != nil || grant != db.current {
		t.Fatal(grant, err)
	}
	if _, err := id.Exchange(ctx, "wrong"); !errors.Is(err, users.ErrExpired) {
		t.Fatal(err)
	}
	code, err := id.Exchange(ctx, "device")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var winners atomic.Int32
	for range 32 {
		wg.Go(func() {
			got, err := id.Resolve(ctx, code)
			if err == nil && got == db.current {
				winners.Add(1)
			} else if !errors.Is(err, users.ErrExpired) {
				t.Errorf("unexpected login %+v, err %v", got, err)
			}
		})
	}
	wg.Wait()
	if winners.Load() != 1 {
		t.Fatalf("ticket used %d times", winners.Load())
	}
	id.codes.Store("web.expired", exchange{db.current.Digest, time.Now().Add(-time.Second)})
	if _, err := id.Resolve(ctx, "web.expired"); !errors.Is(err, users.ErrExpired) {
		t.Fatal(err)
	}
	code, err = id.Exchange(ctx, "device")
	if err != nil {
		t.Fatal(err)
	}
	db.current = users.Login{}
	if _, err := id.Resolve(ctx, code); !errors.Is(err, users.ErrExpired) {
		t.Fatal("revoked ticket", err)
	}
}
