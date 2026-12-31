package service

import (
	"context"
	"errors"
	"flag"

	rpcframework "github.com/v-grabko1999/seagull-rpc"
	"github.com/v-grabko1999/seagull_example/internal/modules/bookmarks"
	"github.com/v-grabko1999/seagull_example/internal/modules/room"
	"github.com/v-grabko1999/seagull_example/internal/modules/users"
	"github.com/v-grabko1999/seagull_example/internal/modules/video"
	"github.com/v-grabko1999/seagull_example/internal/storages/db_sql"
	"github.com/v-grabko1999/seagull_example/seagull"
)

// The application owns Store. Each process gets its own connection pool.
// Each module accesses storage through its own interface.
type Store interface {
	users.Store
	bookmarks.Store
	room.Store
	ProfileID(context.Context, string) (string, error)
	Close() error
}

// WithStore gives the factory an open store and its close function.
// The owner prepares the schema and runs migrations before starting the services.
func WithStore(db Store) (*Factory, error) {
	if db == nil {
		return nil, errors.New("service store is required")
	}
	return &Factory{db: db, users: users.New(db)}, nil
}

// Factory is owned by a single application or worker. Construction is serial.
// Only the gateway may migrate the shared database and reset live grants.
type Factory struct {
	path     string
	migrate  bool
	db       Store
	users    *users.Users
	room     *room.Room
	sessions *sessionAccess
}

// NewFactory is called by each generated executable with its node profile.
// Only the server uses the empty profile.
func NewFactory(profile string) *Factory { return &Factory{migrate: profile == ""} }

// WithDatabase selects the same defaults as the binary and overrides the path.
func WithDatabase(profile, path string) *Factory {
	f := NewFactory(profile)
	f.path = path
	return f
}

func (f *Factory) NodeFlags(flags *flag.FlagSet) {
	flags.StringVar(&f.path, "db", f.path, "Shared SQLite file (defaults to the path in the embedded chat.json)")
}

type settings struct {
	Database struct {
		Path string `json:"path" ini:"path"`
	} `json:"database" ini:"database"`
}

func (f *Factory) open(ctx context.Context) error {
	if f.db != nil {
		return nil
	}
	if f.path == "" {
		cfg, err := seagull.Load[settings]("chat.json")
		if err != nil {
			return err
		}
		if cfg.Database.Path == "" {
			return errors.New("chat.json: database.path is required")
		}
		f.path = cfg.Database.Path
	}
	open := dbsql.OpenNode
	if f.migrate {
		open = dbsql.Open
	}
	db, err := open(ctx, f.path)
	if err != nil {
		return err
	}
	f.db = db
	f.users = users.New(db)
	return nil
}

func (f *Factory) messages() *room.Room {
	if f.room == nil {
		f.room = room.New(f.db)
	}
	return f.room
}

func (f *Factory) access(logger rpcframework.Logger) *sessionAccess {
	if f.sessions == nil {
		f.sessions = newSessionAccess(logger, f.users, f.db.ProfileID)
	}
	return f.sessions
}

func (f *Factory) Chat(ctx context.Context, telemetry rpcframework.Telemetry, logger rpcframework.Logger) (*Chat, error) {
	if err := f.open(ctx); err != nil {
		return nil, err
	}
	return NewChat(f.messages(), NewAuth(f.users), f.users, telemetry, logger), nil
}

func (f *Factory) Video(ctx context.Context) (*Video, error) {
	if err := f.open(ctx); err != nil {
		return nil, err
	}
	return NewVideo(NewAuth(f.users), video.New()), nil
}

func (f *Factory) Accounts(ctx context.Context, logger rpcframework.Logger) (*Accounts, error) {
	if err := f.open(ctx); err != nil {
		return nil, err
	}
	return newAccounts(f.users, f.access(logger)), nil
}

func (f *Factory) Bookmarks(ctx context.Context, logger rpcframework.Logger) (*Bookmarks, error) {
	if err := f.open(ctx); err != nil {
		return nil, err
	}
	return newBookmarks(f.access(logger), bookmarks.New(f.db, f.messages())), nil
}

// Close is called once, including on a partial application startup failure.
func (f *Factory) Close() error {
	if f.sessions != nil {
		f.sessions.Close()
	}
	if f.db != nil {
		return f.db.Close()
	}
	return nil
}
