// Package video streams the embedded sample video in one-second fragments.
package video

import (
	"context"
	_ "embed"
	"encoding/binary"
	"errors"
	"io"
	"time"
)

//go:embed coast.mp4
var coast []byte

type Player struct{ fragments [][]byte }

func New() *Player {
	// Each second of video has a keyframe and a moof box. We find fragment
	// boundaries using top-level box sizes because moof bytes can also occur inside mdat.
	starts := []int{0}
	for pos := 0; pos < len(coast); {
		if len(coast)-pos < 8 {
			panic("truncated MP4 header")
		}
		n := int(binary.BigEndian.Uint32(coast[pos:]))
		if n < 8 || n > len(coast)-pos {
			panic("invalid MP4 box")
		}
		if string(coast[pos+4:pos+8]) == "moof" {
			starts = append(starts, pos)
		}
		pos += n
	}
	p := &Player{}
	starts = append(starts, len(coast))
	for i, end := range starts[1:] {
		p.fragments = append(p.fragments, coast[starts[i]:end])
	}
	return p
}

// Play sends the header and two seconds of video immediately, then one second at a time.
// Each viewer has an independent timer and playback position.
func (p *Player) Play(ctx context.Context, w io.Writer, allowed func() bool) (int, error) {
	total := 0
	for i, fragment := range p.fragments {
		if i > 2 {
			select {
			case <-ctx.Done():
				return total, ctx.Err()
			case <-time.After(time.Second):
			}
		}
		if !allowed() {
			return total, errors.New("Video access denied")
		}
		n, err := w.Write(fragment)
		total += n
		if err != nil {
			return total, err
		}
		if n != len(fragment) {
			return total, io.ErrShortWrite
		}
	}
	return total, nil
}
