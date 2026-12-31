package contracts

import "github.com/v-grabko1999/seagull-rpc/rpc"

// ClientContext provides dependencies to client middleware for one session.
// The virtual client has read-only access to the session.
type ClientContext struct{ Session *rpc.Session }

// NewClientContext binds client middleware to the supplied session view.
func NewClientContext(s *rpc.Session) *ClientContext { return &ClientContext{Session: s} }
