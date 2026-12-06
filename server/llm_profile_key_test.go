package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestAddProfileKeyClonesSettingsAndJoinsGroup(t *testing.T) {
	skipWithoutDSN(t)
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	if m.pg == nil {
		db.SkipNoPG(t)
	}
	ctx := t.Context()
	s := New(ctx, m, t.TempDir(), t.TempDir(), t.TempDir())

	suffix := fmt.Sprintf("-%d", time.Now().UnixNano())
	sourceID, err := m.pg.SaveProfile(&db.LLMProfile{
		Name:           "t-key-group" + suffix,
		Format:         "openai",
		BaseURL:        "https://opencode.ai/inference/go/openai/v1",
		Proxy:          "http://user:pass@proxy.example:3128",
		Model:          "kimi-k3",
		APIKey:         "key-one",
		RatePerSecond:  3,
		Priority:       7,
		PriceInputPerM: 1.25,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = m.pg.Exec("DELETE FROM llm_profiles WHERE name LIKE $1", "t-key-group"+suffix+"%")
	})

	body, _ := json.Marshal(map[string]any{
		"name":     "t-key-group" + suffix + "-backup",
		"api_key":  "key-two",
		"priority": 9,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/llm/profiles/"+strconv.FormatInt(sourceID, 10)+"/keys", bytes.NewReader(body))
	req.SetPathValue("id", strconv.FormatInt(sourceID, 10))
	rec := httptest.NewRecorder()
	s.pgAddProfileKey(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("add key: HTTP %d %s", rec.Code, rec.Body.String())
	}
	var added struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &added); err != nil || added.ID == 0 {
		t.Fatalf("add key response: %+v err=%v", added, err)
	}

	source, err := m.pg.ProfileByID(sourceID)
	if err != nil || source == nil {
		t.Fatalf("source profile: %v %v", source, err)
	}
	clone, err := m.pg.ProfileByID(added.ID)
	if err != nil || clone == nil {
		t.Fatalf("cloned profile: %v %v", clone, err)
	}
	if clone.APIKey != "key-two" {
		t.Fatalf("clone key = %q", clone.APIKey)
	}
	if clone.Format != source.Format || clone.BaseURL != source.BaseURL || clone.Model != source.Model {
		t.Fatalf("clone route = %s %s %s", clone.Format, clone.BaseURL, clone.Model)
	}
	if clone.Proxy != source.Proxy || clone.RatePerSecond != source.RatePerSecond || clone.PriceInputPerM != source.PriceInputPerM {
		t.Fatalf("clone settings = proxy %q rate %v price %v", clone.Proxy, clone.RatePerSecond, clone.PriceInputPerM)
	}
	if clone.Priority != 9 || clone.IsDefault {
		t.Fatalf("clone priority/default = %d %v", clone.Priority, clone.IsDefault)
	}
	if clone.KeyGroup != llmProfileKeyGroup(source) || clone.KeyGroup == "" {
		t.Fatalf("clone key_group = %q, want %q", clone.KeyGroup, llmProfileKeyGroup(source))
	}
}
