package server

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestPlanFingerprintPackageArray(t *testing.T) {
	body := []byte(`[
		{"name":"WordPress","field":"title","match_type":"contains","pattern":"wp-content","technology":"WordPress","priority":120},
		{"name":"nginx","field":"webserver","match_type":"contains","pattern":"nginx","technology":"nginx"}
	]`)
	plan, err := planFingerprintPackage("FingerprintHub", "2024.1", "", "", "rules.json", body)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Name != "fingerprinthub" || plan.Version != "2024.1" {
		t.Fatalf("package = %s@%s", plan.Name, plan.Version)
	}
	if len(plan.Rules) != 2 || plan.Failed != 0 {
		t.Fatalf("rules=%d failed=%d errors=%v", len(plan.Rules), plan.Failed, plan.Errors)
	}
	if plan.Rules[0].Name != "fingerprinthub@2024.1/WordPress" {
		t.Fatalf("rule name = %q", plan.Rules[0].Name)
	}
	if plan.Rules[1].Technology != "nginx" {
		t.Fatalf("technology = %q", plan.Rules[1].Technology)
	}
}

func TestPlanFingerprintPackageWrappedAndSingle(t *testing.T) {
	wrapped := []byte(`{"rules":[{"name":"Grafana","field":"title","pattern":"Grafana","technology":"Grafana"}]}`)
	plan, err := planFingerprintPackage("pkg", "v2", "", "", "wrapped.json", wrapped)
	if err != nil || len(plan.Rules) != 1 {
		t.Fatalf("wrapped plan=%+v err=%v", plan, err)
	}
	single := []byte(`{"name":"Jenkins","field":"url","match_type":"prefix","pattern":"/jenkins","technology":"Jenkins"}`)
	plan, err = planFingerprintPackage("pkg", "v2", "", "", "single.json", single)
	if err != nil || len(plan.Rules) != 1 {
		t.Fatalf("single plan=%+v err=%v", plan, err)
	}
}

func TestPlanFingerprintPackageZip(t *testing.T) {
	body := buildScanContentZip(t, []scanZipEntry{
		{"rules/a.json", `{"name":"A","field":"title","pattern":"a","technology":"A"}`},
		{"rules/b.json", `[{"name":"B","field":"url","pattern":"/b","technology":"B"}]`},
		{"rules/readme.md", "ignored"},
		{"../escape.json", `{"name":"evil","field":"title","pattern":"x","technology":"x"}`},
		{"__MACOSX/._a.json", "junk"},
	})
	plan, err := planFingerprintPackage("hub", "1", "", "", "hub.zip", body)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Rules) != 2 || plan.Failed != 0 {
		t.Fatalf("rules=%d failed=%d errors=%v", len(plan.Rules), plan.Failed, plan.Errors)
	}
	var names []string
	for _, rule := range plan.Rules {
		names = append(names, rule.Name)
	}
	if strings.Join(names, ",") != "hub@1/A,hub@1/B" {
		t.Fatalf("names = %v", names)
	}
}

func TestPlanFingerprintPackageRejectsBadJSON(t *testing.T) {
	plan, err := planFingerprintPackage("hub", "1", "", "", "bad.json", []byte(`{"name":`))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Rules) != 0 || plan.Failed != 1 || len(plan.Errors) != 1 {
		t.Fatalf("plan=%+v", plan)
	}
}

func TestFingerprintPackageRuleNameUTF8Bound(t *testing.T) {
	name := fingerprintPackageRuleName("pkg@1", strings.Repeat("指纹", 100))
	if len(name) > 120 {
		t.Fatalf("name length = %d", len(name))
	}
	if !strings.HasPrefix(name, "pkg@1/") || !utf8.ValidString(name) {
		t.Fatalf("name = %q", name)
	}
}

func TestImportWebFingerprintPackageIdempotent(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("SUNCROW_PG_DSN"))
	if dsn == "" {
		t.Skip("SUNCROW_PG_DSN not set")
	}
	d, err := db.Open(dsn)
	if err != nil {
		t.Skipf("PostgreSQL unavailable: %v", err)
	}
	defer d.Close()
	name := fmt.Sprintf("fp-test-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM web_fingerprint_rules WHERE name LIKE $1`, name+"@%")
	})
	body := []byte(`[{"name":"Grafana","field":"title","pattern":"Grafana","technology":"Grafana"}]`)
	first, err := importWebFingerprintPackage(d, name, "v1", "MIT", "https://example.test/rules", "rules.json", body)
	if err != nil {
		t.Fatal(err)
	}
	if first.Created != 1 || first.Skipped != 0 {
		t.Fatalf("first import = %+v", first)
	}
	second, err := importWebFingerprintPackage(d, name, "v1", "MIT", "https://example.test/rules", "rules.json", body)
	if err != nil {
		t.Fatal(err)
	}
	if second.Created != 0 || second.Skipped != 1 {
		t.Fatalf("second import = %+v", second)
	}
	rules, err := d.ListWebFingerprintRules()
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, rule := range rules {
		if strings.HasPrefix(rule.Name, name+"@v1/") {
			found++
		}
	}
	if found != 1 {
		t.Fatalf("stored rules = %d", found)
	}
}
