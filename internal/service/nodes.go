package service

import "github.com/v-grabko1999/seagull-rpc/rpc"

// Remove these declarations to generate a standalone server.
var (
	_ = rpc.NewNode[ChatNode]("chat")
	_ = rpc.NewNode[VideoNode]("video")
	_ = rpc.NewNode[AV]("chat-video")
)
