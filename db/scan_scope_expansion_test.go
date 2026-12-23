package db

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
)

func TestResolveScanScopeExpandsCompanyAssets(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	suffix := fmt.Sprintf("scope-%d", time.Now().UnixNano())
	root := suffix + ".example.com"
	ip := fmt.Sprintf("203.0.113.%d", time.Now().UnixNano()%200+20)
	var companyID int64
	if err := d.QueryRow(`INSERT INTO companies(name,nkey) VALUES($1,$2) RETURNING id`,
		"Scope "+suffix, suffix).Scan(&companyID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM assets WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM company_scope WHERE company_id=$1`, companyID)
		_, _ = d.Exec(`DELETE FROM companies WHERE id=$1`, companyID)
	})
	if _, err := d.Exec(`INSERT INTO company_scope(company_id,kind,domain,raw,approved_by_operator)
VALUES($1,'domain',$2,$2,true)`, companyID, root); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO company_scope(company_id,kind,net,raw,approved_by_operator)
VALUES($1,'ip',$2::cidr,$2::text,true)`, companyID, ip+"/32"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO assets(type,domain,root_domain,icp,company_id,task_ids)
VALUES('root_domain',$1,$1,'京ICP备 123-1',$2,'{}')`, root, companyID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO assets(type,domain,root_domain,company_id,task_ids)
VALUES('subdomain',$1,$2,$3,'{}')`, "api."+root, root, companyID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO assets(type,url,domain,service_type,company_id,task_ids)
VALUES('service',$1,$2,'http',$3,'{}')`, "https://api."+root+"/", "api."+root, companyID); err != nil {
		t.Fatal(err)
	}
	// Another test or an aborted run may have left a row on the same address
	// from the shared 203.0.113.0/24 test range; clear it before inserting.
	if _, err := d.Exec(`DELETE FROM assets WHERE type='ip' AND ip=$1`, ip); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO assets(type,ip,company_id,task_ids)
VALUES('ip',$1,$2,'{}')`, ip, companyID); err != nil {
		t.Fatal(err)
	}

	var snap struct {
		RootDomains []string       `json:"root_domains"`
		Subdomains  []string       `json:"subdomains"`
		IPs         []string       `json:"ips"`
		URLs        []string       `json:"urls"`
		Resolution  map[string]any `json:"resolution"`
	}
	raw, err := d.Scans().resolveScanScope(0, companyID, scan.Scope{CompanyAssets: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatal(err)
	}
	if !containsString(snap.RootDomains, root) || !containsString(snap.Subdomains, "api."+root) {
		t.Fatalf("snapshot domains = %+v", snap)
	}
	if !containsString(snap.URLs, "https://api."+root+"/") || !containsString(snap.IPs, ip) {
		t.Fatalf("snapshot network targets = %+v", snap)
	}
	if snap.Resolution["root_domains"] != float64(1) && snap.Resolution["root_domains"] != 1 {
		t.Fatalf("resolution = %+v", snap.Resolution)
	}

	rawICP, err := d.Scans().resolveScanScope(0, companyID, scan.Scope{ICPs: []string{" 京icp备 123-1 "}})
	if err != nil {
		t.Fatal(err)
	}
	snap = struct {
		RootDomains []string       `json:"root_domains"`
		Subdomains  []string       `json:"subdomains"`
		IPs         []string       `json:"ips"`
		URLs        []string       `json:"urls"`
		Resolution  map[string]any `json:"resolution"`
	}{}
	if err := json.Unmarshal(rawICP, &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.RootDomains) != 1 || snap.RootDomains[0] != root {
		t.Fatalf("ICP scope = %+v", snap)
	}
	if len(snap.Subdomains) != 0 || len(snap.URLs) != 0 || len(snap.IPs) != 0 {
		t.Fatalf("ICP scope leaked unrelated assets: %+v", snap)
	}
}

func TestResolveScanScopeRequiresCompanyForSelection(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	_, err = d.Scans().resolveScanScope(0, 0, scan.Scope{CompanyAssets: true})
	if err == nil || !strings.Contains(err.Error(), "company_id") {
		t.Fatalf("error = %v", err)
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
