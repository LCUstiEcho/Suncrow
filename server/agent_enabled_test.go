package server

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestAgentEnabledConfigSwitchAndTriggerGate(t *testing.T) {
	pg := openToolsPG(t)
	key := "enabled_switch_test_agent"
	_ = pg.DeleteAgent(key)
	a, err := pg.CreateAgent(key, "Enabled switch test", "temporary test agent")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = pg.DeleteAgent(a.Key)
	})
	tr, err := pg.CreateTrigger(&db.AgentTrigger{
		AgentKey: a.Key, Enabled: true, IntervalSec: 60, IntervalMessage: "tick",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pg.DeleteTrigger(tr.ID) })

	s := &Server{m: &Manager{pg: pg}}
	req := httptest.NewRequest("PUT", "/api/agents/"+a.Key+"/config", strings.NewReader(`{"enabled":false}`))
	req.SetPathValue("key", a.Key)
	rr := httptest.NewRecorder()
	s.pgSaveAgentConfig(rr, req)
	if rr.Code != 200 {
		t.Fatalf("save config status=%d body=%s", rr.Code, rr.Body.String())
	}
	got, err := pg.GetAgentByKey(a.Key)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Enabled {
		t.Fatalf("agent.enabled = %v, want false", got)
	}
	if s.agentRoleEnabled(a.Key) {
		t.Fatal("disabled agent was treated as enabled")
	}
	enabled, err := pg.ListEnabledTriggers()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range enabled {
		if item.ID == tr.ID {
			t.Fatalf("trigger %d for a disabled agent remains schedulable", tr.ID)
		}
	}
	res, err := s.resolveTaskRoleLLM(&Task{}, a.Key)
	if err != nil {
		t.Fatal(err)
	}
	if res.Available || res.Source != "agent_disabled" {
		t.Fatalf("resolve disabled role = %+v", res)
	}

	if err := pg.SetAgentEnabled(a.Key, true); err != nil {
		t.Fatal(err)
	}
	if !s.agentRoleEnabled(a.Key) {
		t.Fatal("re-enabled agent was not treated as enabled")
	}
	enabled, err = pg.ListEnabledTriggers()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range enabled {
		found = found || item.ID == tr.ID
	}
	if !found {
		t.Fatalf("trigger %d did not return after re-enabling its agent", tr.ID)
	}
}
