package linkclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/link"
)

func TestApplyTunnelSnapshotReplacesReservations(t *testing.T) {
	now := time.Now()
	registry := newReservationRegistry()
	tokenA := "sc_egress_testtoken0000000000000000000000"
	first := testPrepare(tokenA, now)
	if err := registry.installTunnelReservation(first, testIdentity("tunnel")); err != nil {
		t.Fatal(err)
	}
	second := first
	second.ReservationID = "res-2"
	second.TaskID = "43"
	if err := registry.installTunnelReservation(second, testIdentity("tunnel")); err != nil {
		t.Fatal(err)
	}
	higher := first
	higher.ScopeRevision = 4
	higher.ScopeCIDRs = []string{"10.20.0.0/16"}
	policies, err := registry.applyTunnelSnapshot(
		[]link.EgressPrepare{higher}, testIdentity("tunnel"),
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := registry.tunnels["res-2"]; ok {
		t.Fatal("removed reservation survived the snapshot")
	}
	if got := registry.tunnels["res-1"]; got == nil || got.Revision != 4 {
		t.Fatalf("replacement reservation = %+v", got)
	}
	if policies["42"] == nil || policies["43"] != nil {
		t.Fatalf("policies = %+v", policies)
	}
}

func TestStateSnapshotChunksApplyInOrder(t *testing.T) {
	now := time.Now()
	registry := newReservationRegistry()
	identity := testIdentity("tunnel")
	seq, err := loadControlSequencer(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	panel, agent := net.Pipe()
	defer panel.Close()
	defer agent.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	writer := &controlWriter{conn: agent, enc: json.NewEncoder(agent)}
	go serveControlMessages(
		ctx, json.NewDecoder(agent), identity, registry, writer, nil,
		newActiveProxyRegistry(), seq,
	)
	enc := json.NewEncoder(panel)
	dec := json.NewDecoder(panel)
	readAck := func() link.EgressAck {
		t.Helper()
		_ = panel.SetReadDeadline(time.Now().Add(2 * time.Second))
		var ack link.EgressAck
		if err := dec.Decode(&ack); err != nil {
			t.Fatal(err)
		}
		return ack
	}
	send := func(seq uint64, msg link.StateSnapshot) {
		t.Helper()
		body, err := json.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		if err := enc.Encode(link.ControlEnvelope{
			V: 1, Seq: seq, ID: fmt.Sprintf("msg-%s-%d", msg.SnapshotID, msg.ChunkIndex),
			Type: link.ControlStateSnapshot, SentAt: now.UTC(), Body: body,
		}); err != nil {
			t.Fatal(err)
		}
	}
	token := "sc_egress_testtoken0000000000000000000000"
	reservation := testPrepare(token, now)
	snapshotID := "snap-1"
	send(3, link.StateSnapshot{
		Type: link.ControlStateSnapshot, RequestID: "chunk-0",
		SnapshotID: snapshotID, ChunkIndex: 0, ChunkTotal: 2, GeneratedAt: now,
	})
	if ack := readAck(); ack.Status != "applying" || ack.Seq != 3 || ack.AppliedSeq != 0 {
		t.Fatalf("chunk 0 ack = %+v", ack)
	}
	send(4, link.StateSnapshot{
		Type: link.ControlStateSnapshot, RequestID: "chunk-1",
		SnapshotID: snapshotID, ChunkIndex: 1, ChunkTotal: 2, GeneratedAt: now,
		TunnelReservations: []link.EgressPrepare{reservation},
	})
	if ack := readAck(); ack.Status != "applied" || ack.Seq != 4 || ack.AppliedSeq != 4 {
		t.Fatalf("chunk 1 ack = %+v", ack)
	}
	if seq.Last() != 4 {
		t.Fatalf("durable seq = %d, want 4", seq.Last())
	}
	registry.mu.Lock()
	got := registry.tunnels[reservation.ReservationID]
	registry.mu.Unlock()
	if got == nil || got.TaskID != reservation.TaskID {
		t.Fatalf("snapshot reservation = %+v", got)
	}
}

func TestStateSnapshotMissingChunkIsRejected(t *testing.T) {
	now := time.Now()
	registry := newReservationRegistry()
	snapshot := &snapshotAssembly{}
	done, err := snapshot.add(0, 5, link.StateSnapshot{
		Type: link.ControlStateSnapshot, SnapshotID: "snap-2",
		ChunkIndex: 0, ChunkTotal: 3, GeneratedAt: now,
	})
	if err != nil || done {
		t.Fatalf("chunk 0: done=%v err=%v", done, err)
	}
	next := snapshot
	if _, err := next.add(0, 7, link.StateSnapshot{
		Type: link.ControlStateSnapshot, SnapshotID: "snap-2",
		ChunkIndex: 2, ChunkTotal: 3, GeneratedAt: now,
	}); err == nil || !strings.Contains(err.Error(), "before chunk") {
		t.Fatalf("gap error = %v", err)
	}
	if len(registry.tunnels) != 0 {
		t.Fatal("assembly mutated the live registry")
	}
}
