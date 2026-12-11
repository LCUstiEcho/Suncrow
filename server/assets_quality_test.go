package server

import (
	"net/http"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestAssetQualityReviewAPI(t *testing.T) {
	h := newScanAPIHarness(t)
	as := h.s.m.pg.Assets()

	id, err := as.UpsertIP(db.UpsertIPReq{IP: "203.0.113.221"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = h.s.m.pg.Exec(`DELETE FROM assets WHERE id=$1`, id) })
	if _, err := h.s.m.pg.Exec(`UPDATE assets SET quality='suspicious', quality_reason='invalid_ip' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}

	rec, out := h.do(http.MethodPost, "/api/assets/quality/review", h.token, map[string]any{
		"ids":     []int64{id},
		"quality": "ok",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("review: %d %s", rec.Code, rec.Body.String())
	}
	if updated, _ := out["updated"].(float64); updated != 1 {
		t.Fatalf("updated = %v", out["updated"])
	}
	var quality string
	if err := h.s.m.pg.QueryRow(`SELECT quality FROM assets WHERE id=$1`, id).Scan(&quality); err != nil {
		t.Fatal(err)
	}
	if quality != db.AssetQualityOK {
		t.Fatalf("quality = %q", quality)
	}

	rec, _ = h.do(http.MethodPost, "/api/assets/quality/review", h.token, map[string]any{
		"ids":     []int64{id},
		"quality": "bogus",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid quality status = %d", rec.Code)
	}
}
