package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/chatbridge"
	"github.com/LCUstiEcho/suncrow/db"
	"github.com/LCUstiEcho/suncrow/intercept"
)

func l5TestUserToken(t *testing.T, d *db.DB, jwtKey []byte, role string) (*db.User, string) {
	t.Helper()
	suffix := fmt.Sprintf("%s-%d", role, time.Now().UnixNano())
	user, err := d.CreateUser(db.NewUser{Username: "l5-" + suffix, Role: role})
	if err != nil {
		t.Fatal(err)
	}
	sessionID := "l5-session-" + suffix
	expiresAt := time.Now().Add(time.Hour)
	if _, err := d.CreateSession(sessionID, user.ID, expiresAt, "test", "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	token, err := signUserJWT(jwtKey, user.ID, sessionID, expiresAt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM user_sessions WHERE user_id=$1`, user.ID)
		_, _ = d.Exec(`DELETE FROM users WHERE id=$1`, user.ID)
	})
	return user, token
}

func TestAccessL5ApprovalRequiresApprovePolicyPG(t *testing.T) {
	dsn, _, err := db.DSN()
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	d, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	jwtKey := []byte("l5-approval-test-key-0123456789abcdef")
	m := &Manager{pg: d, interceptor: intercept.New(d)}
	s := &Server{m: m, jwtKey: jwtKey}
	h := s.Handler()

	_, opToken := l5TestUserToken(t, d, jwtKey, db.UserRoleOperator)
	_, adminToken := l5TestUserToken(t, d, jwtKey, db.UserRoleAdmin)

	newCard := func(toolInput string) int64 {
		t.Helper()
		id, err := d.CreateInterceptPending(0, 0, "", "worker", "access_file_delete", []byte(toolInput), "L5 test")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM intercept_pending WHERE id=$1`, id) })
		return id
	}
	statusOf := func(id int64) string {
		t.Helper()
		p, err := d.GetInterceptPending(id)
		if err != nil || p == nil {
			t.Fatalf("load pending %d: %v", id, err)
		}
		return p.Status
	}
	send := func(token, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	l5Input := `{"requester":"requester-b","action_id":11,"risk_tier":"L5","approval_l5":true}`

	idOp := newCard(l5Input)
	if rec := send(opToken, fmt.Sprintf("/api/intercept/pending/%d/decide", idOp), `{"decision":"allowed"}`); rec.Code != 403 {
		t.Fatalf("operator L5 single approve status = %d, want 403: %s", rec.Code, rec.Body)
	}
	if st := statusOf(idOp); st != "pending" {
		t.Fatalf("operator L5 single approve left status %q, want pending", st)
	}

	idBatch := newCard(l5Input)
	batchRec := send(opToken, "/api/intercept/pending/batch-decide", fmt.Sprintf(`{"ids":[%d],"decision":"allowed"}`, idBatch))
	if batchRec.Code != 200 {
		t.Fatalf("operator L5 batch status = %d, want 200: %s", batchRec.Code, batchRec.Body)
	}
	var batchOut struct {
		Results []struct {
			ID  int64  `json:"id"`
			OK  bool   `json:"ok"`
			Err string `json:"error"`
		} `json:"results"`
	}
	if err := json.Unmarshal(batchRec.Body.Bytes(), &batchOut); err != nil || len(batchOut.Results) != 1 {
		t.Fatalf("batch response parse: %+v err=%v body=%s", batchOut, err, batchRec.Body)
	}
	if batchOut.Results[0].OK {
		t.Fatalf("operator L5 batch item reported ok=true: %s", batchRec.Body)
	}
	if st := statusOf(idBatch); st != "pending" {
		t.Fatalf("operator L5 batch approve left status %q, want pending", st)
	}

	idRiskOnly := newCard(`{"requester":"requester-b","risk_tier":"L5"}`)
	if rec := send(opToken, fmt.Sprintf("/api/intercept/pending/%d/decide", idRiskOnly), `{"decision":"allowed"}`); rec.Code != 403 {
		t.Fatalf("operator risk_tier-only L5 approve status = %d, want 403: %s", rec.Code, rec.Body)
	}

	if rec := send(opToken, fmt.Sprintf("/api/intercept/pending/%d/decide", idBatch), `{"decision":"denied"}`); rec.Code != 200 {
		t.Fatalf("operator L5 deny status = %d, want 200: %s", rec.Code, rec.Body)
	}

	if rec := send(opToken, fmt.Sprintf("/api/intercept/pending/%d/decide", idRiskOnly), `{"decision":"denied"}`); rec.Code != 200 {
		t.Fatalf("operator second L5 deny status = %d, want 200: %s", rec.Code, rec.Body)
	}

	idLow := newCard(`{"requester":"requester-b","risk_tier":"L4","approval_l5":false}`)
	if rec := send(opToken, fmt.Sprintf("/api/intercept/pending/%d/decide", idLow), `{"decision":"allowed"}`); rec.Code != 200 {
		t.Fatalf("operator non-L5 access approve status = %d, want 200: %s", rec.Code, rec.Body)
	}
	if st := statusOf(idLow); st != "allowed" {
		t.Fatalf("operator non-L5 access status = %q, want allowed", st)
	}

	idAdmin := newCard(l5Input)
	if rec := send(adminToken, fmt.Sprintf("/api/intercept/pending/%d/decide", idAdmin), `{"decision":"allowed"}`); rec.Code != 200 {
		t.Fatalf("admin L5 approve status = %d, want 200: %s", rec.Code, rec.Body)
	}
	if st := statusOf(idAdmin); st != "allowed" {
		t.Fatalf("admin L5 status = %q, want allowed", st)
	}
}

func TestChatBridgeL5ApprovalRequiresApprovePolicyPG(t *testing.T) {
	s, _, _ := bridgeCommandServer(t)
	ctx := context.Background()
	pg := s.m.PG()
	opUser := newBridgeApprover(t, pg, db.UserRoleOperator, false)
	adminUser := newBridgeApprover(t, pg, db.UserRoleAdmin, false)
	linkBridgeApprover(t, pg, fakeBridgeKind, "7", opUser)
	linkBridgeApprover(t, pg, fakeBridgeKind, "8", adminUser)

	pressAllow := func(chatUserID string, pendingID int64) chatbridge.CallbackReply {
		t.Helper()
		nonce, err := newApprovalNonce()
		if err != nil {
			t.Fatal(err)
		}
		id, _, err := pg.CreateChatBridgeApproval(ctx, fakeBridgeKind, "100", pendingID, approvalNonceHash(nonce), "L5 approval", time.Now().Add(time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = pg.Exec(`DELETE FROM chat_bridge_approvals WHERE id=$1`, id) })
		msgID := fmt.Sprintf("msg-%d", id)
		if err := pg.SetChatBridgeApprovalMessage(ctx, id, msgID); err != nil {
			t.Fatal(err)
		}
		return s.bridgeApprovalPress(ctx, chatbridge.Request{
			Kind: fakeBridgeKind, ChatID: "100", ChatType: chatbridge.ChatTypePrivate,
			UserID: chatUserID, MessageID: msgID, Args: approvalData(nonce, true),
		})
	}

	newL5 := func() int64 {
		t.Helper()
		id, err := pg.CreateInterceptPending(0, 0, "", "agent", "access_file_delete",
			[]byte(`{"requester":"other","risk_tier":"L5","approval_l5":true}`), "L5 test")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = pg.Exec(`DELETE FROM intercept_pending WHERE id=$1`, id) })
		return id
	}

	opPending := newL5()
	reply := pressAllow("7", opPending)
	if !strings.Contains(reply.Toast, "ApprovePolicy") {
		t.Fatalf("operator chat L5 press toast = %q, want policy refusal", reply.Toast)
	}
	if p, _ := pg.GetInterceptPending(opPending); p == nil || p.Status != "pending" {
		t.Fatalf("operator chat L5 press left status %+v, want pending", p)
	}

	adminPending := newL5()
	reply = pressAllow("8", adminPending)
	if p, _ := pg.GetInterceptPending(adminPending); p == nil || p.Status != "allowed" {
		t.Fatalf("admin chat L5 press status = %+v (toast %q), want allowed", p, reply.Toast)
	}
}
