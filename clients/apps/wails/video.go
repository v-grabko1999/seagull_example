package desktop

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"io"
	"sync"
	"time"

	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull_example/contracts"
)

// playback owns one window's stream and serializes its reads.
type playback struct {
	id       string
	stream   *rpc.TypedStream[contracts.PlayResponse]
	cancel   context.CancelFunc
	read     sync.Mutex
	received int
}

// StartVideo replaces the current playback and returns a handle for reading or
// stopping the new stream. The stream has a one-minute deadline.
func (b *Bridge) StartVideo() (string, error) {
	b.actions.Lock()
	defer b.actions.Unlock()
	c, err := b.link.Current()
	if err != nil {
		return "", err
	}
	b.stopVideo()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	stream, err := c.Video().Play(ctx, &contracts.PlayRequest{})
	if err != nil {
		cancel()
		return "", err
	}
	if err := stream.CloseWrite(); err != nil {
		stream.Close()
		cancel()
		return "", err
	}
	b.video = &playback{id: rand.Text(), stream: stream, cancel: cancel}
	return b.video.id, nil
}

// ReadVideo returns the next base64-encoded video chunk for id. An empty
// string with no error marks EOF after the byte count has been verified.
func (b *Bridge) ReadVideo(id string) (string, error) {
	b.actions.Lock()
	p := b.video
	b.actions.Unlock()
	if p == nil || id != p.id {
		return "", io.ErrClosedPipe
	}
	p.read.Lock()
	defer p.read.Unlock()
	buf := make([]byte, rpc.BlockSize)
	n, err := p.stream.Read(buf)
	if err == nil {
		p.received += n
		return base64.StdEncoding.EncodeToString(buf[:n]), nil
	}
	defer b.StopVideo(id)
	if err != io.EOF {
		return "", err
	}
	result, err := p.stream.Result()
	if err != nil {
		return "", err
	}
	if result.Bytes != p.received {
		return "", io.ErrUnexpectedEOF
	}
	return "", nil
}

// StopVideo closes the current playback if its handle matches id.
func (b *Bridge) StopVideo(id string) {
	b.actions.Lock()
	defer b.actions.Unlock()
	if b.video != nil && b.video.id == id {
		b.stopVideo()
	}
}
func (b *Bridge) stopVideo() {
	if p := b.video; p != nil {
		b.video = nil
		p.stream.Close()
		p.cancel()
	}
}
