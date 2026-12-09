package linkclient

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/link"
)

func TestControlSequencerPersistsAndClassifies(t *testing.T) {
	dir := t.TempDir()
	seq, err := loadControlSequencer(dir)
	if err != nil {
		t.Fatal(err)
	}
	if seq.Last() != 0 {
		t.Fatalf("initial seq = %d", seq.Last())
	}
	if got := seq.accept(2); got != link.ControlOutOfOrder {
		t.Fatalf("accept(2) = %q, want out of order", got)
	}
	if got := seq.accept(1); got != "" {
		t.Fatalf("accept(1) = %q, want process", got)
	}
	if err := seq.commit(1); err != nil {
		t.Fatal(err)
	}
	if got := seq.accept(1); got != "duplicate" {
		t.Fatalf("accept duplicate = %q", got)
	}
	reloaded, err := loadControlSequencer(dir)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Last() != 1 {
		t.Fatalf("persisted seq = %d, want 1", reloaded.Last())
	}
}

func TestServeControlMessagesEnvelopeRejectsGapAndDeduplicates(t *testing.T) {
	panel, agent := net.Pipe()
	defer panel.Close()
	defer agent.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	writer := &controlWriter{conn: agent, enc: json.NewEncoder(agent)}
	dir := t.TempDir()
	seq, err := loadControlSequencer(dir)
	if err != nil {
		t.Fatal(err)
	}
	go serveControlMessages(
		ctx, json.NewDecoder(agent), testIdentity("tunnel"),
		newReservationRegistry(), writer, nil, newActiveProxyRegistry(), seq,
	)
	enc := json.NewEncoder(panel)
	readAck := func() link.EgressAck {
		t.Helper()
		_ = panel.SetReadDeadline(time.Now().Add(2 * time.Second))
		var ack link.EgressAck
		if err := json.NewDecoder(panel).Decode(&ack); err != nil {
			t.Fatal(err)
		}
		return ack
	}
	send := func(value uint64, kind string) {
		t.Helper()
		body, err := json.Marshal(map[string]string{"request_id": "req-" + kind})
		if err != nil {
			t.Fatal(err)
		}
		if err := enc.Encode(link.ControlEnvelope{
			V: 1, Seq: value, ID: "msg-" + kind, Type: kind,
			SentAt: time.Now().UTC(), Body: body,
		}); err != nil {
			t.Fatal(err)
		}
	}

	send(2, "noop")
	ack := readAck()
	if ack.Status != link.ControlOutOfOrder || ack.Seq != 2 || ack.AppliedSeq != 0 {
		t.Fatalf("gap ack = %+v", ack)
	}
	send(1, "noop")
	ack = readAck()
	if ack.Status != "rejected" || ack.Seq != 1 || ack.AppliedSeq != 1 ||
		ack.RequestID != "req-noop" {
		t.Fatalf("processed ack = %+v", ack)
	}
	send(1, "noop")
	ack = readAck()
	if ack.Status != "duplicate" || ack.Seq != 1 || ack.AppliedSeq != 1 ||
		ack.RequestID != "req-noop" {
		t.Fatalf("duplicate ack = %+v", ack)
	}
	reloaded, err := loadControlSequencer(dir)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Last() != 1 {
		t.Fatalf("persisted seq = %d, want 1", reloaded.Last())
	}
}
