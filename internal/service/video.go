package service

import (
	"errors"
	"io"

	"github.com/v-grabko1999/seagull-rpc/cluster"
	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull_example/contracts"
	"github.com/v-grabko1999/seagull_example/internal/modules/video"
)

func VideoPlacement() (cluster.Access, cluster.Router) {
	return cluster.Access{Read: []string{"user", "membership"}}, nil
}

type Video struct {
	VideoNode
	AV
	auth   Auth
	player *video.Player
}

func NewVideo(auth Auth, player *video.Player) *Video { return &Video{auth: auth, player: player} }

func (s *Video) Play(r rpc.Request, _ *contracts.PlayRequest, stream rpc.Duplex, out *contracts.PlayResponse) error {
	var b [1]byte
	if n, err := stream.Read(b[:]); n != 0 || err != io.EOF {
		if err != nil {
			return err
		}
		return errors.New("The video stream does not accept input")
	}
	var failure error
	n, err := s.player.Play(r, stream, func() bool { _, failure = s.auth.Check(r); return failure == nil })
	if failure != nil {
		return failure
	}
	out.Bytes = n
	return err
}
