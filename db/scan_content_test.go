package db

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
)

func TestScanContentLifecycle(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	store := d.Scans()
	name := fmt.Sprintf("content-lifecycle-%d", time.Now().UnixNano())
	body := []byte("admin\napi\nlogin\n")
	sum := sha256.Sum256(body)
	item, err := store.CreateScanContent("wordlist", name, "paths.txt", hex.EncodeToString(sum[:]), body, "tester")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_content WHERE id=$1`, item.ID) })
	if item.Name != name || item.SizeBytes != int64(len(body)) || item.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("created content = %+v", item)
	}
	items, err := store.ListScanContent("wordlist")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, listed := range items {
		if listed.ID == item.ID {
			found = true
			if listed.SizeBytes != int64(len(body)) {
				t.Fatalf("listed content = %+v", listed)
			}
		}
	}
	if !found {
		t.Fatal("created content not listed")
	}
	got, gotBody, err := store.GetScanContent(item.ID)
	if err != nil || got.Name != name || string(gotBody) != string(body) {
		t.Fatalf("GetScanContent = %+v %q %v", got, gotBody, err)
	}
	if _, err := store.CreateScanContent("wordlist", name, "other.txt", hex.EncodeToString(sum[:]), body, "tester"); !errors.Is(err, ErrScanContentExists) {
		t.Fatalf("duplicate name error = %v", err)
	}
	if err := store.DeleteScanContent(item.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.GetScanContent(item.ID); !errors.Is(err, ErrScanContentNotFound) {
		t.Fatalf("deleted content error = %v", err)
	}
}

func TestScanContentReferenceValidationAndDeleteGuard(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	store := d.Scans()
	suffix := time.Now().UnixNano()
	contentName := fmt.Sprintf("content-ref-%d", suffix)
	profileName := fmt.Sprintf("content-profile-%d", suffix)
	body := []byte("admin\n")
	sum := sha256.Sum256(body)
	item, err := store.CreateScanContent("wordlist", contentName, "paths.txt", hex.EncodeToString(sum[:]), body, "tester")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_content WHERE id=$1`, item.ID) })
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_profiles WHERE name=$1`, profileName) })

	definition := func(engine string, params map[string]any) json.RawMessage {
		raw, _ := json.Marshal(scan.ProfileDefinition{
			Version: 1,
			Stages: []scan.StageDefinition{{
				ID: "stage", Stage: "discovery", Engine: engine, Input: "http_url", Params: params,
			}},
		})
		return raw
	}
	if _, err := store.CreateScanProfile(CreateScanProfileReq{
		Name: profileName, Definition: definition("ffuf", map[string]any{
			scan.ParamWordlistContentID: item.ID,
		}), Enabled: true,
	}); err != nil {
		t.Fatalf("create profile with content: %v", err)
	}
	if err := store.DeleteScanContent(item.ID); !errors.Is(err, ErrScanContentInUse) {
		t.Fatalf("delete referenced content error = %v", err)
	}
	if _, err := store.CreateScanProfile(CreateScanProfileReq{
		Name: profileName, Definition: definition("ffuf", map[string]any{
			scan.ParamWordlistContentID: int64(1 << 60),
		}), Enabled: true,
	}); !errors.Is(err, ErrScanContentInvalid) {
		t.Fatalf("missing content error = %v", err)
	}
	if _, err := store.CreateScanProfile(CreateScanProfileReq{
		Name: profileName, Definition: definition("nuclei", map[string]any{
			scan.ParamTemplateContentIDs: []int64{item.ID},
		}), Enabled: true,
	}); !errors.Is(err, ErrScanContentInvalid) {
		t.Fatalf("kind mismatch error = %v", err)
	}
	if _, err := d.Exec(`DELETE FROM scan_profiles WHERE name=$1`, profileName); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteScanContent(item.ID); err != nil {
		t.Fatalf("delete unreferenced content: %v", err)
	}

	templateName := fmt.Sprintf("template-ref-%d", suffix)
	templateBody := []byte("id: x\ninfo:\n  name: x\n")
	templateSum := sha256.Sum256(templateBody)
	template, err := store.CreateScanContent("nuclei_template", templateName, "cve.yaml",
		hex.EncodeToString(templateSum[:]), templateBody, "tester")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_content WHERE id=$1`, template.ID) })
	if _, err := store.CreateScanProfile(CreateScanProfileReq{
		Name: profileName + "-nuclei", Definition: definition("nuclei", map[string]any{
			scan.ParamTemplateContentIDs: []int64{template.ID},
		}), Enabled: true,
	}); err != nil {
		t.Fatalf("create nuclei profile with template: %v", err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_profiles WHERE name=$1`, profileName+"-nuclei") })
	if err := store.DeleteScanContent(template.ID); !errors.Is(err, ErrScanContentInUse) {
		t.Fatalf("delete template referenced by profile = %v", err)
	}
}

func TestScanContentDeleteGuardActiveWorkItem(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	store := d.Scans()
	suffix := time.Now().UnixNano()
	name := fmt.Sprintf("content-active-%d", suffix)
	body := []byte("admin\n")
	sum := sha256.Sum256(body)
	item, err := store.CreateScanContent("wordlist", name, "paths.txt", hex.EncodeToString(sum[:]), body, "tester")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_content WHERE id=$1`, item.ID) })
	var jobID, stepID int64
	if err := d.QueryRow(`
INSERT INTO scan_jobs(name,status,origin,target_source,scope_snapshot)
VALUES($1,'queued','manual','manual','{}'::jsonb) RETURNING id`, name).Scan(&jobID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_jobs WHERE id=$1`, jobID) })
	if err := d.QueryRow(`INSERT INTO scan_steps(job_id,stage,ordinal) VALUES($1,'directories',1) RETURNING id`, jobID).
		Scan(&stepID); err != nil {
		t.Fatal(err)
	}
	params, _ := json.Marshal(map[string]any{scan.ParamWordlistContentID: item.ID})
	if _, err := d.Exec(`
INSERT INTO scan_work_items(job_id,step_id,engine,input_key,inputs,params,state)
VALUES($1,$2,'ffuf','example.com','{}'::jsonb,$3::jsonb,'pending')`, jobID, stepID, params); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteScanContent(item.ID); !errors.Is(err, ErrScanContentInUse) {
		t.Fatalf("delete content referenced by active work item = %v", err)
	}
	if _, err := d.Exec(`UPDATE scan_jobs SET status='completed' WHERE id=$1`, jobID); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteScanContent(item.ID); err != nil {
		t.Fatalf("delete content after job finished: %v", err)
	}
}

func TestResolveContentParamsTxMapsReferences(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	store := d.Scans()
	suffix := time.Now().UnixNano()
	create := func(kind, name, filename string) *ScanContent {
		body := []byte("admin\n")
		sum := sha256.Sum256(body)
		item, err := store.CreateScanContent(kind, fmt.Sprintf("%s-%d", name, suffix), filename,
			hex.EncodeToString(sum[:]), body, "tester")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM scan_content WHERE id=$1`, item.ID) })
		return item
	}
	wordlist := create("wordlist", "resolve-wordlist", "paths.txt")
	template := create("nuclei_template", "resolve-template", "cve.yaml")

	tx, err := d.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()

	params := map[string]any{
		"wordlist":                   "/builtin/words.txt",
		"templates":                  "http/cves/",
		scan.ParamWordlistContentID:  float64(wordlist.ID),
		scan.ParamTemplateContentIDs: []any{float64(template.ID)},
	}
	raw, err := resolveContentParamsTx(tx, params)
	if err != nil {
		t.Fatalf("resolveContentParamsTx: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	wantWordlist := fmt.Sprintf("/work/content-%d.txt", wordlist.ID)
	if got["wordlist"] != wantWordlist {
		t.Fatalf("wordlist = %v, want %s", got["wordlist"], wantWordlist)
	}
	wantTemplate := fmt.Sprintf("/work/content-%d.yaml", template.ID)
	templates := contentTemplateList(got["templates"])
	if len(templates) != 2 || templates[0] != "http/cves/" || templates[1] != wantTemplate {
		t.Fatalf("templates = %#v, want [http/cves/ %s]", templates, wantTemplate)
	}

	if _, err := resolveContentParamsTx(tx, map[string]any{
		scan.ParamTemplateContentIDs: []any{float64(wordlist.ID)},
	}); err == nil {
		t.Fatal("wordlist used as nuclei template did not fail")
	}
	if _, err := resolveContentParamsTx(tx, map[string]any{
		scan.ParamWordlistContentID: template.ID,
	}); err == nil {
		t.Fatal("template used as wordlist did not fail")
	}
}
