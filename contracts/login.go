package contracts

import "github.com/v-grabko1999/seagull-rpc/rpc"

// ResumeRequest signs in using a previously issued device ticket.
type ResumeRequest struct {
	rpc.Public
	Ticket string
}

// Validate checks the ticket length before the server looks it up.
func (q *ResumeRequest) Validate() error {
	if len(q.Ticket) < 20 || len(q.Ticket) > 128 {
		return rpc.Invalid("Ticket", "Invalid credential")
	}
	return nil
}

// LogoutRequest signs out the current device. All also revokes the profile's
// tickets on other devices.
type LogoutRequest struct {
	Auth
	All bool
}

// BeforeRoute requires a current room grant for sign-out.
func (q *LogoutRequest) BeforeRoute(r rpc.Request) error {
	return (&Member{}).BeforeRoute(r)
}
