package integration

import (
	"strings"
	"testing"

	"github.com/v-grabko1999/seagull_example/contracts"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

// BenchmarkPlacementBaseline repeats the operations from the archived
// baseline. SQLite persistence changes the absolute cost of both operations.
func BenchmarkPlacementBaseline(b *testing.B) {
	quietBenchmark(b)
	for _, mode := range []string{"mono", "idle", "chat"} {
		b.Run(mode, func(b *testing.B) {
			d := benchCluster(b, mode == "mono", false)
			c := d.dial(b, "Marta", nil)
			if mode == "chat" {
				d.join(b, "chat-1", 4, "chat")
			}
			nodes := 0
			if mode == "chat" {
				nodes = 1
			}
			verify := d.stableLinks(b, nodes)
			for _, op := range []string{"HistoryEmpty", "Send128"} {
				b.Run(op, func(b *testing.B) {
					body := strings.Repeat("s", 128)
					b.ReportAllocs()
					for b.Loop() {
						if op == "Send128" {
							if _, err := c.Post(body); err != nil {
								b.Fatal(err)
							}
						} else if err := c.Chat().History(&contracts.HistoryRequest{}, &contracts.History{}); err != nil {
							b.Fatal(err)
						}
					}
					verify()
				})
			}
		})
	}
}

func dialWS(base string, receive func(testkit.Event)) (*testkit.Client, error) {
	return testkit.DialTransport(base, receive, "ws")
}
