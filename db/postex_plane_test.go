package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestPostexPlaneMigrationShape(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })

	for _, table := range []string{
		"c2_providers", "webshell_connections", "postex_sessions",
		"postex_actions", "postex_artifacts", "finding_postex_actions",
	} {
		var exists bool
		if err := d.QueryRow(`SELECT to_regclass($1) IS NOT NULL`, table).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if !exists {
			t.Errorf("table %s is missing", table)
		}
	}
	for _, col := range []struct{ table, column string }{
		{"intercept_pending", "expires_at"},
		{"audit_events", "asset_id"},
		{"audit_events", "postex_session_id"},
		{"audit_events", "postex_action_id"},
		{"audit_events", "egress_scope_revision"},
		{"audit_events", "risk_tier"},
	} {
		var exists bool
		if err := d.QueryRow(`SELECT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_name=$1 AND column_name=$2
		)`, col.table, col.column).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if !exists {
			t.Errorf("%s.%s is missing", col.table, col.column)
		}
	}
	var applied bool
	if err := d.QueryRow(`SELECT EXISTS (
		SELECT 1 FROM schema_migrations WHERE version=92 AND name='0092_postex_plane.sql'
	)`).Scan(&applied); err != nil {
		t.Fatal(err)
	}
	if !applied {
		t.Error("migration 0092 is not recorded")
	}
	for _, key := range []string{SettingAccessEnabled, SettingAccessTaskEgress, SettingC2Enabled, SettingAccessPolicyEpoch} {
		if _, ok, err := d.GetSetting(key); err != nil || !ok {
			t.Errorf("setting %s: ok=%v err=%v", key, ok, err)
		}
	}
}

// Emergency stop is a single transaction: all three gates must close and the
// policy epoch must advance so actions snapshotted against the old policy are
// denied by the dispatcher.
func TestStopAccessPlaneClosesAllGatesAndBumpsEpoch(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })

	before, err := d.AccessPlaneConfig()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.SetAccessPlaneConfig(before) })
	if err := d.SetAccessPlaneConfig(AccessPlaneConfig{
		Enabled: true, C2Enabled: true, TaskEgressEnabled: true, PolicyEpoch: before.PolicyEpoch,
	}); err != nil {
		t.Fatal(err)
	}

	epoch, err := d.StopAccessPlane()
	if err != nil {
		t.Fatal(err)
	}
	if epoch <= before.PolicyEpoch {
		t.Fatalf("epoch = %d, want > %d", epoch, before.PolicyEpoch)
	}
	cfg, err := d.AccessPlaneConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Enabled || cfg.C2Enabled || cfg.TaskEgressEnabled {
		t.Fatalf("stop left a gate open: %+v", cfg)
	}
	if cfg.PolicyEpoch != epoch {
		t.Fatalf("stored epoch = %d, returned %d", cfg.PolicyEpoch, epoch)
	}
}

func cleanupPostexTestCompany(t *testing.T, d *DB, companyID int64) {
	t.Helper()
	statements := []string{
		`DELETE FROM finding_postex_actions WHERE action_id IN (
			SELECT id FROM postex_actions WHERE company_id=$1)`,
		`DELETE FROM postex_artifacts WHERE company_id=$1`,
		`DELETE FROM postex_actions WHERE company_id=$1`,
		`DELETE FROM postex_sessions WHERE company_id=$1`,
		`DELETE FROM webshell_connections WHERE company_id=$1`,
		`DELETE FROM c2_listeners WHERE company_id=$1`,
		`DELETE FROM c2_providers WHERE company_id=$1`,
		`DELETE FROM audit_events WHERE company_id=$1`,
		`DELETE FROM assets WHERE company_id=$1`,
		`DELETE FROM company_scope WHERE company_id=$1`,
		`DELETE FROM company_authorizations WHERE company_id=$1`,
		`DELETE FROM companies WHERE id=$1`,
	}
	for _, q := range statements {
		if _, err := d.Exec(q, companyID); err != nil {
			t.Errorf("cleanup %q: %v", q, err)
		}
	}
}

func TestWebShellConnectionSecretAndTargetValidation(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	ctx := context.Background()

	suffix := time.Now().UnixNano()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("Postex WS %d", suffix), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupPostexTestCompany(t, d, companyID) })

	host := fmt.Sprintf("shell-%d.example.test", suffix)
	var assetID int64
	if err := d.QueryRow(`
INSERT INTO assets(type, url, domain, root_domain, port, company_id)
VALUES ('endpoint',$2,$3,'example.test',80,$1)
RETURNING id`, companyID, "http://"+host+"/shell.php", host).Scan(&assetID); err != nil {
		t.Fatal(err)
	}
	const password = "webshell-super-secret"
	conn, err := d.CreateWebShellConnection(ctx, WebShellConnectionInput{
		CompanyID: companyID,
		AssetID:   assetID,
		Transport: "direct",
		Name:      "ws-test",
		URL:       "http://" + host + "/shell.php",
		ShellType: "php",
		Secret:    json.RawMessage(`{"password":"` + password + `","headers":{"User-Agent":"suncrow"}}`),
	}, "tester", false)
	if err != nil {
		t.Fatal(err)
	}
	if !conn.SecretSet {
		t.Error("secret_set is false after create")
	}
	var raw string
	if err := d.QueryRow(`SELECT secret::text FROM webshell_connections WHERE id=$1`, conn.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, password) || !isSealed(colWebshellSecret, raw) {
		t.Fatalf("stored connection secret is not sealed: %s", raw)
	}
	list, err := d.ListWebShellConnections(ctx, WebShellConnectionFilter{CompanyID: companyID})
	if err != nil || len(list) != 1 {
		t.Fatalf("list connections: len=%d err=%v", len(list), err)
	}
	if list[0].SecretSet != true {
		t.Error("list lost secret_set")
	}

	if _, err := d.CreateWebShellConnection(ctx, WebShellConnectionInput{
		CompanyID: companyID,
		AssetID:   assetID,
		Transport: "direct",
		Name:      "ws-secret-in-query",
		URL:       "http://" + host + "/shell.php?pass=leak",
		ShellType: "php",
	}, "tester", false); !errors.Is(err, ErrWebShellConnectionInvalid) {
		t.Fatalf("secret query parameter: err=%v, want ErrWebShellConnectionInvalid", err)
	}
	if _, err := d.CreateWebShellConnection(ctx, WebShellConnectionInput{
		CompanyID: companyID,
		AssetID:   assetID,
		Transport: "direct",
		Name:      "ws-wrong-target",
		URL:       fmt.Sprintf("http://other-%d.example.test/shell.php", suffix),
		ShellType: "php",
	}, "tester", false); !errors.Is(err, ErrAccessTargetMismatch) {
		t.Fatalf("mismatched target: err=%v, want ErrAccessTargetMismatch", err)
	}
}

func TestC2ProviderSecretAndLifecycle(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	ctx := context.Background()

	suffix := time.Now().UnixNano()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("Postex C2 %d", suffix), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupPostexTestCompany(t, d, companyID) })

	const cert = "operator-mtls-secret"
	p, err := d.CreateC2Provider(ctx, C2ProviderInput{
		Name:      "sliver-test",
		CompanyID: companyID,
		Endpoint:  "grpc+tls://127.0.0.1:31337",
		TLSMode:   "verify",
		Credential: json.RawMessage(fmt.Sprintf(
			`{"cert":%q,"key":"key-material","ca":"ca-material","token":"operator-token"}`, cert)),
	}, "tester")
	if err != nil {
		t.Fatal(err)
	}
	if !p.CredentialSet || p.Status != "unknown" {
		t.Fatalf("provider = %+v", p)
	}
	var raw string
	if err := d.QueryRow(`SELECT credential::text FROM c2_providers WHERE id=$1`, p.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, cert) || !isSealed(colC2Credential, raw) {
		t.Fatalf("stored provider credential is not sealed: %s", raw)
	}
	credential, err := d.C2ProviderCredential(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if credential.Token != "operator-token" {
		t.Fatalf("operator token was not preserved: %+v", credential)
	}
	list, err := d.ListC2Providers(ctx, C2ProviderFilter{CompanyID: companyID})
	if err != nil || len(list) != 1 {
		t.Fatalf("list providers: len=%d err=%v", len(list), err)
	}
	if list[0].CredentialSet != true || list[0].Endpoint == "" {
		t.Fatalf("masked provider = %+v", list[0])
	}

	newEndpoint := "grpc+tls://127.0.0.2:31337"
	updated, err := d.UpdateC2Provider(ctx, p.ID, C2ProviderUpdate{Endpoint: &newEndpoint})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != "degraded" {
		t.Fatalf("trust-boundary update status=%s, want degraded", updated.Status)
	}
	disabled, err := d.DisableC2Provider(ctx, p.ID)
	if err != nil || disabled.Status != "disabled" {
		t.Fatalf("disable: status=%v err=%v", disabled, err)
	}
	enabled, err := d.EnableC2Provider(ctx, p.ID)
	if err != nil || enabled.Status != "unknown" {
		t.Fatalf("enable: status=%v err=%v", enabled, err)
	}
}

func TestC2ListenerMirrorSyncAndStale(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	ctx := context.Background()

	suffix := time.Now().UnixNano()
	companyID, _, err := d.Companies().UpsertCompany(fmt.Sprintf("Postex Listeners %d", suffix), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupPostexTestCompany(t, d, companyID) })

	provider, err := d.CreateC2Provider(ctx, C2ProviderInput{
		Name:      "sliver-listeners",
		CompanyID: companyID,
		Endpoint:  "grpc+tls://127.0.0.1:31337",
		TLSMode:   "verify",
		Credential: json.RawMessage(
			`{"cert":"cert-material","key":"key-material","ca":"ca-material","token":"operator-token"}`),
	}, "tester")
	if err != nil {
		t.Fatal(err)
	}

	first, err := d.SyncC2ProviderListeners(ctx, provider.ID, companyID, []C2ListenerSnapshot{
		{
			ExternalJobID: "7",
			Name:          "https-prod",
			Description:   "company listener",
			Protocol:      "https",
			Port:          443,
			Domains:       []string{"c2.example.test", "c2.example.test"},
			ProfileName:   "prod-profile",
		},
		{
			ExternalJobID: "8",
			Name:          "mtls-lab",
			Protocol:      "mtls",
			Port:          8888,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.Seen != 2 || first.Inserted != 2 || first.Stale != 0 {
		t.Fatalf("first sync = %+v", first)
	}
	list, err := d.ListC2Listeners(ctx, C2ListenerFilter{CompanyID: companyID, ProviderID: provider.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("listeners = %d, want 2", len(list))
	}
	if list[0].Status != "online" || list[0].ProviderName != provider.Name {
		t.Fatalf("listener view = %+v", list[0])
	}

	second, err := d.SyncC2ProviderListeners(ctx, provider.ID, companyID, []C2ListenerSnapshot{{
		ExternalJobID: "7",
		Name:          "https-prod-v2",
		Protocol:      "https",
		Port:          8443,
		Domains:       []string{"c2.example.test"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if second.Seen != 1 || second.Updated != 1 || second.Stale != 1 {
		t.Fatalf("second sync = %+v", second)
	}
	list, err = d.ListC2Listeners(ctx, C2ListenerFilter{CompanyID: companyID, ProviderID: provider.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("listeners after stale sync = %d, want 2", len(list))
	}
	byJob := map[string]*C2Listener{}
	for _, item := range list {
		byJob[item.ExternalJobID] = item
	}
	if byJob["7"] == nil || byJob["7"].Name != "https-prod-v2" || byJob["7"].Status != "online" {
		t.Fatalf("updated listener = %+v", byJob["7"])
	}
	if byJob["8"] == nil || byJob["8"].Status != "stale" {
		t.Fatalf("stale listener = %+v", byJob["8"])
	}
}

func TestAccessPlaneConfigFailClosed(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	before, err := d.AccessPlaneConfig()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = d.SetAccessPlaneConfig(before)
	})

	want := AccessPlaneConfig{Enabled: true, C2Enabled: true, TaskEgressEnabled: false, PolicyEpoch: before.PolicyEpoch}
	if err := d.SetAccessPlaneConfig(want); err != nil {
		t.Fatal(err)
	}
	got, err := d.AccessPlaneConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("config = %+v, want %+v", got, want)
	}
	epoch, err := d.BumpAccessPolicyEpoch()
	if err != nil {
		t.Fatal(err)
	}
	if epoch != want.PolicyEpoch+1 {
		t.Fatalf("policy epoch=%d, want %d", epoch, want.PolicyEpoch+1)
	}
	if err := d.SetSetting(SettingAccessPolicyEpoch, "not-a-number"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.AccessPlaneConfig(); err == nil {
		t.Fatal("malformed policy epoch must fail closed")
	}
	if err := d.SetSetting(SettingAccessPolicyEpoch, fmt.Sprint(epoch)); err != nil {
		t.Fatal(err)
	}
}
