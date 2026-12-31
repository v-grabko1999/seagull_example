package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

func compressionOK(actual rpc.CompressionStat, mode, digest string) bool {
	if !actual.Known || actual.DictionaryHash != digest {
		return false
	}
	switch mode {
	case "off":
		return !actual.Enabled && actual.Algorithm == "off"
	case "zstd":
		return actual.Enabled && actual.Algorithm == "zstd" && actual.DictionaryHash == ""
	case "zstd-dict":
		return actual.Enabled && actual.Algorithm == "zstd" && actual.DictionaryHash != ""
	}
	return false
}

// Check both peers. Checking the channel alone misses a fallback followed
// by another successful migration to the same channel during the run.
func (p plan) links(ctx context.Context, clients []*testkit.Client) (state, error) {
	var s state
	req, err := http.NewRequestWithContext(ctx, "GET", gatewayURL+"/lab/state", nil)
	if err != nil {
		return s, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return s, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return s, fmt.Errorf("lab state: %s", res.Status)
	}
	if err = json.NewDecoder(res.Body).Decode(&s); err != nil {
		return s, err
	}
	if s.Routing != p.Route || len(s.Nodes) != p.Nodes {
		return s, fmt.Errorf("routing %s nodes %d, want %s / %d", s.Routing, len(s.Nodes), p.Route, p.Nodes)
	}
	for name, n := range s.Nodes {
		if !compressionOK(n.Compression, p.NodeCompression, p.NodeDictionaryHash) {
			return s, fmt.Errorf("node %s has not negotiated %s", name, p.NodeCompression)
		}
		if n.Channel != p.NodeTransport || n.Session == "" {
			return s, fmt.Errorf("node %s on %q, want %s", name, n.Channel, p.NodeTransport)
		}
	}
	peers := make(map[string]link, len(clients))
	for i, c := range clients {
		session := c.Conn.Session()
		if session == nil || session.Context().Err() != nil {
			return s, fmt.Errorf("disconnected client %d", i)
		}
		status := session.Stats()
		remote, ok := s.Clients[session.ID()]
		if !compressionOK(remote.Compression, p.Compression, p.DictionaryHash) || remote.Compression != session.Endpoint().CompressionStats() {
			return s, fmt.Errorf("client %d has not negotiated %s", i, p.Compression)
		}
		if !ok || status.Transport != p.Transport || remote.Channel != status.Transport || status.Epoch != remote.Epoch {
			return s, fmt.Errorf("client %d is on %s / %s at epochs %d / %d, want %s", i, status.Transport, remote.Channel, status.Epoch, remote.Epoch, p.Transport)
		}
		peers[session.ID()] = remote
	}
	if len(peers) != len(clients) {
		return s, fmt.Errorf("only %d unique client sessions", len(peers))
	}
	s.Clients = peers
	return s, nil
}

func (p plan) await(ctx context.Context, clients []*testkit.Client) (state, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	for {
		s, err := p.links(ctx, clients)
		if err == nil {
			return s, nil
		}
		select {
		case <-ctx.Done():
			return s, fmt.Errorf("migration: %w", err)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (p plan) calls(before, after state) (map[string]uint64, error) {
	for id, v := range before.Clients {
		if now, ok := after.Clients[id]; !ok || now != v {
			return nil, fmt.Errorf("changed client session or channel")
		}
	}
	calls := make(map[string]uint64)
	var total uint64
	for id, v := range before.Nodes {
		now, ok := after.Nodes[id]
		if !ok || now.Session != v.Session || now.link != v.link || now.Calls < v.Calls {
			return nil, fmt.Errorf("node %s changed session, channel or counters", id)
		}
		calls[id] = now.Calls - v.Calls
		total += calls[id]
	}
	if total > uint64(p.Operations) || (p.Nodes != 0 && total == 0) {
		return nil, fmt.Errorf("got %d remote Chat calls for %d ops", total, p.Operations)
	}
	return calls, nil
}
