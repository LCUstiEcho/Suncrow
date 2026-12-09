package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/link"
)

func snapshotTestReservation(index int) link.EgressPrepare {
	return link.EgressPrepare{
		Type: link.ControlEgressPrepare, RequestID: fmt.Sprintf("req-%d", index),
		ReservationID: fmt.Sprintf("res-%d", index), TaskID: fmt.Sprintf("%d", 100+index),
		CompanyID: 7, ScopeRevision: 3,
		ScopeCIDRs: []string{"10.10.0.0/16"}, TokenHash: strings.Repeat("a", 64),
		MaxStreams: 4,
	}
}

func TestBuildSnapshotChunksEmptyEmitsOneChunk(t *testing.T) {
	chunks, err := buildSnapshotChunks(nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 1 || chunks[0].ChunkIndex != 0 || chunks[0].ChunkTotal != 1 {
		t.Fatalf("chunks = %+v", chunks)
	}
	if !chunks[0].WorkerReset || len(chunks[0].TunnelReservations) != 0 {
		t.Fatalf("empty snapshot = %+v", chunks[0])
	}
}

func TestBuildSnapshotChunksSplitsAndPreservesOrder(t *testing.T) {
	const count = 80
	reservations := make([]link.EgressPrepare, 0, count)
	for i := 0; i < count; i++ {
		reservation := snapshotTestReservation(i)
		reservation.ScopeDomains = []string{fmt.Sprintf(
			"host-%d.%s.example", i, strings.Repeat("segment-", 120),
		)}
		reservations = append(reservations, reservation)
	}
	chunks, err := buildSnapshotChunks(reservations, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}
	var total int
	for i, chunk := range chunks {
		if chunk.ChunkIndex != i || chunk.ChunkTotal != len(chunks) {
			t.Fatalf("chunk %d has index=%d total=%d", i, chunk.ChunkIndex, chunk.ChunkTotal)
		}
		raw, err := json.Marshal(chunk)
		if err != nil {
			t.Fatal(err)
		}
		if len(raw) > maxSnapshotChunkBytes {
			t.Fatalf("chunk %d is %d bytes", i, len(raw))
		}
		total += len(chunk.TunnelReservations)
	}
	if total != count {
		t.Fatalf("chunk reservations = %d, want %d", total, count)
	}
}

func TestBuildSnapshotChunksRejectsOversizedReservation(t *testing.T) {
	reservation := snapshotTestReservation(0)
	reservation.ScopeDomains = []string{strings.Repeat("a", maxSnapshotChunkBytes+1)}
	if _, err := buildSnapshotChunks([]link.EgressPrepare{reservation}, false); err == nil {
		t.Fatal("oversized reservation was accepted")
	}
}
