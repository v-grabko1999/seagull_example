package service

import (
	"errors"
	"io"

	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull_example/contracts"
	"github.com/v-grabko1999/seagull_example/internal/modules/room"
)

// Export uses the return direction of a duplex stream. The caller closes its
// write half immediately. Only the record count travels in the RPC response.
func (s *Chat) Export(r rpc.Request, _ *contracts.ChatExportRequest, stream rpc.Duplex, out *contracts.ChatExportResponse) error {
	var buf [1]byte
	if _, err := io.ReadFull(stream, buf[:]); err != io.EOF {
		if err != nil {
			return err
		}
		return errors.New("Transcript export does not accept input")
	}
	if _, err := s.auth.Check(r); err != nil {
		return err
	}
	messages, err := s.room.History(r)
	if err != nil {
		return err
	}
	count, err := room.WriteTranscript(stream, messages)
	out.Count = count
	return err
}
