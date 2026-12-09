package db

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestControlOutboxReplayAckAndExpiry(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()

	companyID, _, err := d.Companies().UpsertCompany(
		fmt.Sprintf("Control Outbox %d", time.Now().UnixNano()), "",
	)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = d.Exec(`DELETE FROM runners WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM company_authorizations WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
	}()
	if _, err := d.Exec(`
INSERT INTO company_authorizations
    (company_id, authorized_by, authorization_ref, starts_at, ends_at)
VALUES ($1, 'test', $2, now(), now() + interval '1 day')`,
		companyID, fmt.Sprintf("control-outbox-%d", time.Now().UnixNano())); err != nil {
		t.Fatal(err)
	}

	store := d.ProxyNodes()
	node, err := store.Create(context.Background(), ProxyNodeCreate{
		Name: "control-outbox", CompanyID: companyID, ExecutionMode: "tunnel",
	}, "test")
	if err != nil {
		t.Fatal(err)
	}
	build := func(seq uint64, id string, sentAt time.Time) (any, error) {
		return map[string]any{
			"v": 1, "seq": seq, "id": id, "type": "drain",
			"sent_at": sentAt, "body": map[string]any{"reason": "test"},
		}, nil
	}
	ctx := context.Background()
	for want := uint64(1); want <= 3; want++ {
		entry, err := store.EnqueueControl(ctx, node.ID, "drain", build)
		if err != nil {
			t.Fatal(err)
		}
		if entry.Seq != want {
			t.Fatalf("seq = %d, want %d", entry.Seq, want)
		}
		var envelope struct {
			V    int             `json:"v"`
			Seq  uint64          `json:"seq"`
			ID   string          `json:"id"`
			Type string          `json:"type"`
			Body json.RawMessage `json:"body"`
		}
		if err := json.Unmarshal(entry.Payload, &envelope); err != nil {
			t.Fatal(err)
		}
		if envelope.V != 1 || envelope.Seq != want || envelope.ID == "" ||
			envelope.Type != "drain" || len(envelope.Body) == 0 {
			t.Fatalf("envelope = %+v payload=%s", envelope, entry.Payload)
		}
	}
	if err := store.AckControl(ctx, node.ID, 2); err != nil {
		t.Fatal(err)
	}
	pending, err := store.PendingControls(ctx, node.ID, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 2 || pending[0].Seq != 1 || pending[1].Seq != 3 {
		t.Fatalf("pending = %+v, want seq 1 and 3", pending)
	}
	for _, seq := range []uint64{1, 3} {
		if err := store.AckControl(ctx, node.ID, seq); err != nil {
			t.Fatal(err)
		}
	}
	pending, err = store.PendingControls(ctx, node.ID, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Fatalf("pending after ack = %+v", pending)
	}

	expired, err := store.EnqueueControl(ctx, node.ID, "drain", build)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`
UPDATE runner_control_outbox SET expires_at=now() - interval '1 second'
WHERE runner_id=$1 AND seq=$2`, node.ID, int64(expired.Seq)); err != nil {
		t.Fatal(err)
	}
	hasExpired, err := store.HasExpiredUnacked(ctx, node.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !hasExpired {
		t.Fatal("expired unacked control was not reported")
	}
	pending, err = store.PendingControls(ctx, node.ID, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Fatalf("expired control was returned for replay: %+v", pending)
	}
	if err := store.AckControlThrough(ctx, node.ID, expired.Seq); err != nil {
		t.Fatal(err)
	}
	hasExpired, err = store.HasExpiredUnacked(ctx, node.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if hasExpired {
		t.Fatal("ack watermark did not clear the expired row")
	}
}

func TestAdvanceControlSeqOnlyMovesForward(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	companyID, _, err := d.Companies().UpsertCompany(
		fmt.Sprintf("Control Seq Heal %d", time.Now().UnixNano()), "",
	)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = d.Exec(`DELETE FROM runners WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM company_authorizations WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
	}()
	if _, err := d.Exec(`
INSERT INTO company_authorizations
    (company_id, authorized_by, authorization_ref, starts_at, ends_at)
VALUES ($1, 'test', $2, now(), now() + interval '1 day')`,
		companyID, fmt.Sprintf("control-seq-heal-%d", time.Now().UnixNano())); err != nil {
		t.Fatal(err)
	}
	store := d.ProxyNodes()
	node, err := store.Create(context.Background(), ProxyNodeCreate{
		Name: "control-seq-heal", CompanyID: companyID, ExecutionMode: "tunnel",
	}, "test")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	got, err := store.AdvanceControlSeq(ctx, node.ID, 42)
	if err != nil {
		t.Fatal(err)
	}
	if got != 42 {
		t.Fatalf("advance = %d, want 42", got)
	}
	got, err = store.AdvanceControlSeq(ctx, node.ID, 7)
	if err != nil {
		t.Fatal(err)
	}
	if got != 42 {
		t.Fatalf("rewind = %d, want 42", got)
	}
	entry, err := store.EnqueueControl(ctx, node.ID, "drain",
		func(seq uint64, id string, sentAt time.Time) (any, error) {
			return map[string]any{"v": 1, "seq": seq, "id": id, "type": "drain"}, nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if entry.Seq != 43 {
		t.Fatalf("next seq = %d, want 43", entry.Seq)
	}
}

func TestControlOutboxConcurrentSequenceIsUnique(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()

	companyID, _, err := d.Companies().UpsertCompany(
		fmt.Sprintf("Control Seq %d", time.Now().UnixNano()), "",
	)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = d.Exec(`DELETE FROM runners WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM company_authorizations WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
	}()
	if _, err := d.Exec(`
INSERT INTO company_authorizations
    (company_id, authorized_by, authorization_ref, starts_at, ends_at)
VALUES ($1, 'test', $2, now(), now() + interval '1 day')`,
		companyID, fmt.Sprintf("control-seq-%d", time.Now().UnixNano())); err != nil {
		t.Fatal(err)
	}
	store := d.ProxyNodes()
	node, err := store.Create(context.Background(), ProxyNodeCreate{
		Name: "control-seq", CompanyID: companyID, ExecutionMode: "tunnel",
	}, "test")
	if err != nil {
		t.Fatal(err)
	}
	const workers = 20
	seqs := make(chan uint64, workers)
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			entry, err := store.EnqueueControl(
				context.Background(), node.ID, "drain",
				func(seq uint64, id string, sentAt time.Time) (any, error) {
					return map[string]any{
						"v": 1, "seq": seq, "id": id, "type": "drain", "sent_at": sentAt,
					}, nil
				},
			)
			if err != nil {
				errs <- err
				return
			}
			seqs <- entry.Seq
		}()
	}
	wg.Wait()
	close(seqs)
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	seen := map[uint64]bool{}
	for seq := range seqs {
		if seq == 0 || seq > workers || seen[seq] {
			t.Fatalf("invalid or duplicate seq %d (seen=%v)", seq, seen)
		}
		seen[seq] = true
	}
	if len(seen) != workers {
		t.Fatalf("got %d unique seqs, want %d", len(seen), workers)
	}
}
