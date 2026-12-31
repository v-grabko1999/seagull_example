// Command chatdict trains the benchmark dictionary on independent synthetic
// eight-event batches. No messages from a benchmark or real database are read.
package main

import (
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/vmihailenco/msgpack/v5"

	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull_example/contracts"
)

func train(out string) error {
	dir, err := os.MkdirTemp("", "chatdict-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	args := []string{"--train", "-q", "-T1", "--maxdict=8192", "--dictID=10452857", "-o", out}
	rng := rand.New(rand.NewPCG(12, 39))
	for i := range 1024 {
		batch := rpc.BatchRequest{OrderedEvents: true}
		for j := range 8 {
			m := contracts.Message{ID: 10000 + i*8 + j, Author: fmt.Sprintf("member%04d", rng.IntN(700)),
				Body:        fmt.Sprintf("Тестове повідомлення про замовлення %d", rng.IntN(100000)),
				OperationID: fmt.Sprintf("sample-%016x-%06d", rng.Uint64(), i*8+j),
				Time:        1700000000000 + int64(i*8+j)}
			batch.Calls = append(batch.Calls, rpc.BatchOperation{Method: "Inbox.Receive", Args: contracts.InboxRequest{Message: m}})
		}
		data, err := msgpack.Marshal(batch)
		if err != nil {
			return err
		}
		path := filepath.Join(dir, fmt.Sprintf("%04d", i))
		if err = os.WriteFile(path, data, 0600); err != nil {
			return err
		}
		args = append(args, path)
	}
	cmd := exec.Command("zstd", args...)
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "go run ./cmd/chatdict ../../seagull/config/chat.dict")
		os.Exit(2)
	}
	if err := train(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
