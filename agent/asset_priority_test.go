package agent

import (
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

func priorityScoreValue(score *float64) string {
	if score == nil {
		return "nil"
	}
	return strconv.FormatFloat(*score, 'f', 3, 64)
}

func TestCPEIdentityParsesModernAndLegacyFormats(t *testing.T) {
	vendor, product, version := cpeIdentity("cpe:2.3:a:apache:http_server:2.4.58:*:*:*:*:*:*:*")
	if vendor != "apache" || product != "http_server" || version != "2.4.58" {
		t.Fatalf("modern CPE = %q/%q/%q", vendor, product, version)
	}
	vendor, product, version = cpeIdentity("cpe:/a:apache:http_server:2.4.58")
	if vendor != "apache" || product != "http_server" || version != "2.4.58" {
		t.Fatalf("legacy CPE = %q/%q/%q", vendor, product, version)
	}
}

func TestPriorityRiskSignalRejectsGenericTokenMatches(t *testing.T) {
	now := time.Now().UTC()
	observed := observedAssetPriorityProducts(&db.Asset{
		Technologies: []string{"Facebook Pixel:2.9.444", "Windows Server"},
		WebServer:    "Microsoft-IIS/10.0",
		ServiceName:  "https",
	})
	for _, cpe := range []string{
		"cpe:2.3:a:google:android_pixel:*:*:*:*:*:*:*",
		"cpe:2.3:a:trueconf:server:*:*:*:*:*:*:*",
		"cpe:2.3:a:vendor:manager:*:*:*:*:*:*:*",
	} {
		signal := db.AssetPriorityRiskSignal{
			CVEID: "CVE-TEST-GENERIC", CVSS: 9.8, KEVAddedAt: "2026-01-01",
			CPEs: []string{cpe}, UpdatedAt: now,
		}
		if match, ok := evaluatePriorityRiskSignal(signal, observed); ok {
			t.Fatalf("generic or unrelated CPE %q matched as %+v", cpe, match)
		}
	}
	azureObserved := observedAssetPriorityProducts(&db.Asset{Technologies: []string{"Azure"}})
	for _, cpe := range []string{
		"cpe:2.3:a:microsoft:azure_api_management:*:*:*:*:*:*:*",
		"cpe:2.3:a:microsoft:azure_portal:*:*:*:*:*:*:*",
	} {
		signal := db.AssetPriorityRiskSignal{
			CVEID: "CVE-TEST-AZURE", CVSS: 9.8, KEVAddedAt: "2026-01-01",
			CPEs: []string{cpe}, UpdatedAt: now,
		}
		if match, ok := evaluatePriorityRiskSignal(signal, azureObserved); ok {
			t.Fatalf("generic Azure platform fingerprint matched specific product %q as %+v", cpe, match)
		}
	}
}

func TestPriorityRiskSignalMatchesProductFamilyAndExactVersion(t *testing.T) {
	now := time.Now().UTC()

	windowsObserved := observedAssetPriorityProducts(&db.Asset{Technologies: []string{"Windows Server"}})
	windowsSignal := db.AssetPriorityRiskSignal{
		CVEID: "CVE-TEST-WINDOWS", CVSS: 8.1, KEVAddedAt: "2026-01-01",
		CPEs: []string{"cpe:2.3:o:microsoft:windows:*:*:*:*:*:*:*:*"}, UpdatedAt: now,
	}
	match, ok := evaluatePriorityRiskSignal(windowsSignal, windowsObserved)
	if !ok || match.Rating != 2 || match.ExactVersion || match.MatchType != "product_family" {
		t.Fatalf("Windows family match = %+v ok=%v", match, ok)
	}

	service := db.AssetServiceDetail{
		Product: "Apache HTTP Server", Version: "2.4.49",
		State: "open", LastSeen: now,
	}
	apacheSignal := db.AssetPriorityRiskSignal{
		CVEID: "CVE-TEST-APACHE", CVSS: 9.8, KEVAddedAt: "2026-01-01",
		CPEs: []string{"cpe:2.3:a:apache:http_server:2.4.49:*:*:*:*:*:*:*"}, UpdatedAt: now,
	}
	match, ok = evaluatePriorityRiskSignal(apacheSignal, observedServicePriorityProducts(service))
	if !ok || match.Rating != 4 || !match.ExactVersion || match.MatchType != "exact_product_version" {
		t.Fatalf("Apache exact version match = %+v ok=%v", match, ok)
	}

	service.Version = "2.4.50"
	if match, ok := evaluatePriorityRiskSignal(apacheSignal, observedServicePriorityProducts(service)); ok {
		t.Fatalf("incompatible Apache version matched: %+v", match)
	}

	service.Product = "nginx"
	service.Version = ""
	nginxSignal := db.AssetPriorityRiskSignal{
		CVEID: "CVE-TEST-NGINX", CVSS: 7.5,
		CPEs: []string{"cpe:2.3:a:nginx:nginx:*:*:*:*:*:*:*:*"}, UpdatedAt: now,
	}
	match, ok = evaluatePriorityRiskSignal(nginxSignal, observedServicePriorityProducts(service))
	if !ok || match.Rating != 3 || match.ExactVersion || match.MatchType != "exact_product" {
		t.Fatalf("nginx exact product match = %+v ok=%v", match, ok)
	}

	iisObserved := observedAssetPriorityProducts(&db.Asset{WebServer: "Microsoft-IIS/10.0"})
	iisSignal := db.AssetPriorityRiskSignal{
		CVEID: "CVE-TEST-IIS", CVSS: 9.8, KEVAddedAt: "2026-01-01",
		CPEs: []string{"cpe:2.3:a:microsoft:internet_information_services_iis:10.0:*:*:*:*:*:*:*"}, UpdatedAt: now,
	}
	match, ok = evaluatePriorityRiskSignal(iisSignal, iisObserved)
	if !ok || match.Rating != 4 || !match.ExactVersion {
		t.Fatalf("IIS alias match = %+v ok=%v", match, ok)
	}
}

func TestScorePriorityEntryUsesConcreteRiskAndCurrentExposure(t *testing.T) {
	now := time.Now().UTC()
	asset := &db.Asset{
		ID: 1, Type: "service", ServiceType: "http",
		URL: "https://example.test", Domain: "example.test",
		Technologies: []string{"Craft CMS"},
	}
	signals := []db.AssetPriorityRiskSignal{{
		CVEID: "CVE-TEST-CRAFT", CVSS: 9.8, KEVAddedAt: "2026-01-01",
		CPEs: []string{"cpe:2.3:a:craft-cms:craft-cms:*:*:*:*:*:*:*"}, UpdatedAt: now,
	}}
	candidate := scorePriorityEntry(asset, "https://example.test", nil, nil, signals, observedAssetPriorityProducts(asset))
	if candidate.PriorityScore == nil || *candidate.PriorityScore < 60 ||
		candidate.ScoreBasis != "risk_backed" || candidate.PriorityBand == "insufficient_data" {
		t.Fatalf("risk-only candidate score=%s band=%s basis=%s, want numeric risk_backed score", priorityScoreValue(candidate.PriorityScore), candidate.PriorityBand, candidate.ScoreBasis)
	}
	if priorityComponentRating(candidate.ScoreComponents, "weakness") != 3 || len(candidate.EvidenceRiskSignals) != 1 {
		t.Fatalf("risk component not populated: %+v", candidate.ScoreComponents["weakness"])
	}

	applyPriorityObservedExposure(&candidate, priorityObservedExposure{
		Rating: 3, Applicable: true, ObservedAt: now, Reason: "test exposure",
	})
	withExposure := 0.0
	if candidate.PriorityScore != nil {
		withExposure = *candidate.PriorityScore
	}
	if candidate.PriorityScore == nil || !priorityComponentApplicable(candidate.ScoreComponents, "exposure") ||
		candidate.ScoreBasis != "risk_backed" {
		t.Fatalf("risk+exposure score=%s band=%s basis=%s, exposure not applied", priorityScoreValue(candidate.PriorityScore), candidate.PriorityBand, candidate.ScoreBasis)
	}

	candidate.EntryKind = "asset"
	candidate.EntryKey = "self"
	applyPriorityBusinessImpact(&candidate, map[string]db.AssetPriorityBusinessImpact{
		"1|asset|self": {Rating: 4, Rationale: "core customer portal", UpdatedAt: now, ActorName: "tester"},
	})
	if candidate.PriorityScore == nil || *candidate.PriorityScore <= withExposure ||
		!priorityComponentApplicable(candidate.ScoreComponents, "impact") {
		t.Fatalf("risk+exposure+impact score=%s, want a higher score than without impact (%.3f)", priorityScoreValue(candidate.PriorityScore), withExposure)
	}
	setAssetPrioritySelectionReason(&candidate, priorityObservedExposure{Rating: 3, Applicable: true, ObservedAt: now})
	if !strings.Contains(candidate.SelectionReason, "Operator-rated business impact is 4/5.") {
		t.Fatalf("operator impact missing from reason: %q", candidate.SelectionReason)
	}
}

func TestScorePriorityEntryWithoutWeaknessStaysInsufficient(t *testing.T) {
	now := time.Now().UTC()
	asset := &db.Asset{ID: 2, Type: "subdomain", Domain: "plain.example.test"}
	candidate := scorePriorityEntry(asset, asset.Domain, nil, nil, nil, observedAssetPriorityProducts(asset))
	applyPriorityObservedExposure(&candidate, priorityObservedExposure{
		Rating: 3, Applicable: true, ObservedAt: now, Reason: "test exposure",
	})
	if candidate.PriorityScore == nil || math.Abs(*candidate.PriorityScore-59) > 0.001 ||
		candidate.ScoreBasis != "inspection_only" || candidate.PriorityBand != "normal" {
		t.Fatalf("exposure-only candidate score=%s band=%s basis=%s, want capped 59/normal/inspection_only", priorityScoreValue(candidate.PriorityScore), candidate.PriorityBand, candidate.ScoreBasis)
	}
}

func TestAssetPriorityDoesNotTrustSelfReportedFindingVerification(t *testing.T) {
	asset := &db.Asset{ID: 11, Type: "service", ServiceType: "http", URL: "https://prio.example.test", Domain: "prio.example.test"}
	selfReported := db.AssetPriorityFinding{
		AssetID: asset.ID, FindingID: 1, Name: "SQLi", Severity: "critical",
		Status: "confirmed", VerificationStatus: "verified", POELevel: 4, ProofVerified: false,
	}
	candidate := scorePriorityEntry(asset, asset.URL, []db.AssetPriorityFinding{selfReported}, nil, nil, nil)
	if candidate.NeedsFindingReview {
		t.Fatalf("confirmed/verified/poe fields without a server proof must not mark a finding for review: %+v", candidate)
	}
	if rating := priorityComponentRating(candidate.ScoreComponents, "weakness"); rating > 3 {
		t.Fatalf("finding without a server proof must stay capped at rating 3, got %v", rating)
	}

	proven := selfReported
	proven.FindingID = 2
	proven.ProofVerified = true
	candidate = scorePriorityEntry(asset, asset.URL, []db.AssetPriorityFinding{proven}, nil, nil, nil)
	if !candidate.NeedsFindingReview {
		t.Fatalf("server-verified finding must still trigger finding review: %+v", candidate)
	}
	if rating := priorityComponentRating(candidate.ScoreComponents, "weakness"); rating <= 3 {
		t.Fatalf("server-verified finding must keep its full severity rating, got %v", rating)
	}
}

func TestScorePriorityServiceEntryWithoutCPE(t *testing.T) {
	now := time.Now().UTC()
	asset := &db.Asset{ID: 3, IP: "10.0.0.10", Domain: "service.example.test"}
	service := db.AssetServiceDetail{
		AssetID: 3, IP: "10.0.0.10", Port: 443, Protocol: "tcp", State: "open",
		Product: "Apache HTTP Server", Version: "2.4.49", LastSeen: now,
	}
	signal := db.AssetPriorityRiskSignal{
		CVEID: "CVE-TEST-SERVICE", CVSS: 9.8, KEVAddedAt: "2026-01-01",
		CPEs: []string{"cpe:2.3:a:apache:http_server:2.4.49:*:*:*:*:*:*:*"}, UpdatedAt: now,
	}
	candidate := scorePriorityServiceEntry(asset, service, nil, []db.AssetPriorityRiskSignal{signal})
	if candidate.PriorityScore == nil || *candidate.PriorityScore < 60 || candidate.PriorityBand != "high" {
		t.Fatalf("service without CPE score=%s band=%s", priorityScoreValue(candidate.PriorityScore), candidate.PriorityBand)
	}
	if len(candidate.EvidenceRiskSignals) != 1 || candidate.EvidenceRiskSignals[0]["version_match"] != true {
		t.Fatalf("service risk evidence=%+v", candidate.EvidenceRiskSignals)
	}

	service.Product = "server"
	service.Version = ""
	generic := scorePriorityServiceEntry(asset, service, nil, []db.AssetPriorityRiskSignal{signal})
	if generic.PriorityScore == nil || math.Abs(*generic.PriorityScore-float64(assetPriorityInspectionOnlyCap)) > 0.001 ||
		generic.ScoreBasis != "inspection_only" || len(generic.EvidenceRiskSignals) != 0 {
		t.Fatalf("generic service product produced score=%s band=%s basis=%s evidence=%+v", priorityScoreValue(generic.PriorityScore), generic.PriorityBand, generic.ScoreBasis, generic.EvidenceRiskSignals)
	}
}

func TestAssetPriorityExposureUsesCurrentStructuredEvidence(t *testing.T) {
	now := time.Now().UTC()
	old := now.Add(-45 * 24 * time.Hour)
	status := 200

	stale := assetPriorityExposure(
		db.AssetHTTPDetail{StatusCode: &status, ObservedAt: old}, true,
		[]db.AssetServiceDetail{{Port: 443, Protocol: "tcp", State: "open", LastSeen: old}},
	)
	if stale.Applicable {
		t.Fatalf("stale evidence should not be applicable: %+v", stale)
	}

	httpOnly := assetPriorityExposure(
		db.AssetHTTPDetail{StatusCode: &status, ObservedAt: now}, true,
		[]db.AssetServiceDetail{{Port: 443, Protocol: "tcp", State: "closed", LastSeen: now}},
	)
	if !httpOnly.Applicable || httpOnly.Rating != 2 {
		t.Fatalf("HTTP-only exposure=%+v, want rating 2", httpOnly)
	}

	withService := assetPriorityExposure(
		db.AssetHTTPDetail{StatusCode: &status, ObservedAt: now}, true,
		[]db.AssetServiceDetail{{Port: 443, Protocol: "tcp", State: "open", LastSeen: now}},
	)
	if !withService.Applicable || withService.Rating != 3 {
		t.Fatalf("HTTP+service exposure=%+v, want rating 3", withService)
	}
}

func TestPriorityV3BranchesAndInspectionOnlyCap(t *testing.T) {
	now := time.Now().UTC()
	status := 200
	asset := &db.Asset{
		ID: 101, Type: "service", ServiceType: "http", URL: "https://portal.example.test",
		Domain: "portal.example.test", PageTitle: "Admin Portal",
		Technologies: []string{"nginx"}, ServiceProduct: "nginx", ServiceVersion: "1.24.0",
		WebServer: "nginx/1.24.0", TLS: []byte(`{"issuer":"test"}`),
	}
	observation := db.AssetHTTPDetail{
		AssetID: asset.ID, URL: asset.URL, FinalURL: asset.URL, StatusCode: &status,
		Server: "nginx/1.24.0", TLS: map[string]any{"issuer": "test"}, ObservedAt: now,
	}

	inspectionOnly := scorePriorityHTTPEntry(asset, observation, nil, nil, nil)
	if inspectionOnly.PriorityScore == nil || inspectionOnly.ScoreBasis != "inspection_only" {
		t.Fatalf("inspection-only score=%s basis=%s", priorityScoreValue(inspectionOnly.PriorityScore), inspectionOnly.ScoreBasis)
	}
	if *inspectionOnly.PriorityScore > float64(assetPriorityInspectionOnlyCap) || inspectionOnly.PriorityBand == "high" || inspectionOnly.PriorityBand == "critical" {
		t.Fatalf("inspection-only escaped cap: score=%s band=%s", priorityScoreValue(inspectionOnly.PriorityScore), inspectionOnly.PriorityBand)
	}

	proven := db.AssetPriorityFinding{
		AssetID: asset.ID, FindingID: 1, Name: "SQL injection", Severity: "critical",
		Status: "confirmed", VerificationStatus: "verified", POELevel: 4, ProofVerified: true,
	}
	risky := scorePriorityHTTPEntry(asset, observation, nil, []db.AssetPriorityFinding{proven}, nil)
	if risky.PriorityScore == nil || risky.ScoreBasis != "risk_backed" || risky.PriorityBand != "high" {
		t.Fatalf("risk-backed score=%s band=%s basis=%s, want high risk_backed", priorityScoreValue(risky.PriorityScore), risky.PriorityBand, risky.ScoreBasis)
	}
	if *risky.PriorityScore <= float64(assetPriorityInspectionOnlyCap) {
		t.Fatalf("risk-backed score %s should be able to exceed the inspection-only cap", priorityScoreValue(risky.PriorityScore))
	}
}

func TestPriorityEntryWithoutLocatorStaysInsufficientData(t *testing.T) {
	candidate := scorePriorityEntry(&db.Asset{ID: 102}, "", nil, nil, nil, nil)
	if candidate.PriorityScore != nil || candidate.ScoreBasis != "unobserved" || candidate.PriorityBand != "insufficient_data" {
		t.Fatalf("unlocated entry score=%s basis=%s band=%s", priorityScoreValue(candidate.PriorityScore), candidate.ScoreBasis, candidate.PriorityBand)
	}
}

func TestPriorityHTTPProfileReachesFullCompletenessWithFieldSources(t *testing.T) {
	now := time.Now().UTC()
	status := 200
	asset := &db.Asset{
		ID: 103, Type: "service", ServiceType: "http", URL: "https://profile.example.test",
		Domain: "profile.example.test", PageTitle: "Profile App",
		Technologies: []string{"React:18.2"}, ServiceProduct: "nginx", ServiceVersion: "1.24.0",
	}
	observation := db.AssetHTTPDetail{
		AssetID: asset.ID, URL: asset.URL, FinalURL: asset.URL, StatusCode: &status,
		Server: "nginx/1.24.0", TLS: map[string]any{"fingerprint": "sha256:test"}, ObservedAt: now,
	}
	candidate := scorePriorityHTTPEntry(asset, observation, nil, nil, nil)
	if candidate.ProfileCompleteness != 100 || candidate.ProfileStatus != "current" {
		t.Fatalf("HTTP profile completeness=%d status=%s missing=%v", candidate.ProfileCompleteness, candidate.ProfileStatus, candidate.MissingProfile)
	}
	fields, ok := candidate.ScoreComponents["profile_fields"].(map[string]any)
	if !ok || len(fields) < 8 {
		t.Fatalf("profile_fields evidence=%#v", candidate.ScoreComponents["profile_fields"])
	}
	statusField, _ := fields["http_status"].(map[string]any)
	if statusField["source"] != "asset_http_details" || statusField["status"] != "current" {
		t.Fatalf("http_status field evidence=%#v", statusField)
	}
}

func TestPriorityFindingsAttachOnlyToMatchingEndpoint(t *testing.T) {
	now := time.Now().UTC()
	status := 200
	asset := &db.Asset{ID: 104, Type: "service", ServiceType: "http", URL: "https://app.example.test", Domain: "app.example.test"}
	observation := db.AssetHTTPDetail{
		AssetID: asset.ID, URL: asset.URL, FinalURL: asset.URL, StatusCode: &status, ObservedAt: now,
	}
	direct := db.AssetPriorityFinding{AssetID: asset.ID, FindingID: 1, Severity: "high", Status: "confirmed", ProofVerified: true, EndpointKeys: []string{"https://app.example.test/"}}
	wrongEndpoint := db.AssetPriorityFinding{AssetID: asset.ID, FindingID: 2, Severity: "critical", Status: "confirmed", EndpointKeys: []string{"https://admin.example.test/"}}
	assetWide := db.AssetPriorityFinding{AssetID: asset.ID, FindingID: 3, Severity: "medium", Status: "confirmed"}
	matched := priorityFindingsForHTTP(asset, observation, []db.AssetPriorityFinding{direct, wrongEndpoint, assetWide})
	if len(matched) != 2 {
		t.Fatalf("HTTP matches=%+v, want direct and asset-wide findings only", matched)
	}
	for _, finding := range matched {
		switch finding.FindingID {
		case 1:
			if finding.InheritedFromAsset {
				t.Fatalf("exact endpoint finding marked inherited: %+v", finding)
			}
		case 3:
			if !finding.InheritedFromAsset {
				t.Fatalf("asset-wide finding was not marked inherited: %+v", finding)
			}
		default:
			t.Fatalf("non-matching endpoint finding leaked: %+v", finding)
		}
	}

	otherAsset := &db.Asset{ID: 105, Type: "domain", Domain: "other.example.test"}
	otherObservation := db.AssetHTTPDetail{AssetID: otherAsset.ID, URL: "https://other.example.test", StatusCode: &status, ObservedAt: now}
	if got := priorityFindingsForHTTP(otherAsset, otherObservation, []db.AssetPriorityFinding{wrongEndpoint}); len(got) != 0 {
		t.Fatalf("endpoint-bound finding leaked to another asset: %+v", got)
	}
}

func TestPriorityInspectionValueAppliesCooldownAndBlockedState(t *testing.T) {
	now := time.Now().UTC()
	asset := &db.Asset{ID: 106, Type: "domain", Domain: "cooldown.example.test"}
	candidate := scorePriorityEntry(asset, asset.Domain, nil, nil, nil, nil)
	if candidate.EntryKind != "asset" {
		candidate.EntryKind = "asset"
	}
	action := db.AssetEntryAction{AssetID: asset.ID, ActionType: "review_profile_gaps", Result: "success_no_new_info", ExecutedAt: now.Add(-time.Hour)}
	applyPriorityInspectionValue(&candidate, false, false, map[string]db.AssetEntryAction{"review_profile_gaps": action})
	if candidate.cooldownUntil == nil || !strings.Contains(candidate.cooldownNote, "cooldown until") {
		t.Fatalf("cooldown not applied: until=%v note=%q", candidate.cooldownUntil, candidate.cooldownNote)
	}
	breakdown, _ := candidate.ScoreComponents["inspection_value"].(map[string]any)["breakdown"].([]map[string]any)
	found := false
	for _, item := range breakdown {
		if item["factor"] == "no_information_cooldown" && item["points"] == -2 {
			found = true
		}
	}
	if !found {
		t.Fatalf("cooldown breakdown missing: %#v", breakdown)
	}

	blocked := candidate
	blocked.BlockReason = ""
	blocked.cooldownUntil = nil
	blockedAction := db.AssetEntryAction{AssetID: asset.ID, ActionType: "review_profile_gaps", Result: "blocked", ExecutedAt: now.Add(-time.Minute), ErrorText: "policy denied"}
	applyPriorityInspectionValue(&blocked, false, false, map[string]db.AssetEntryAction{"review_profile_gaps": blockedAction})
	if blocked.BlockReason != "policy denied" {
		t.Fatalf("blocked reason=%q", blocked.BlockReason)
	}
}

func TestPriorityDiversityPromotesAtMostTwoEntriesPerAsset(t *testing.T) {
	input := []priorityEntryCandidate{
		{AssetID: 1, Label: "a1"}, {AssetID: 1, Label: "a2"}, {AssetID: 1, Label: "a3"},
		{AssetID: 2, Label: "b1"}, {AssetID: 2, Label: "b2"},
	}
	got := applyPriorityDiversity(input)
	want := []string{"a1", "a2", "b1", "b2", "a3"}
	if len(got) != len(want) {
		t.Fatalf("diversity length=%d want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].Label != want[i] {
			t.Fatalf("diversity order=%v want %v", []string{got[0].Label, got[1].Label, got[2].Label, got[3].Label, got[4].Label}, want)
		}
	}
}

func TestPriorityActionsForEntryPreferExactEntryAndIgnoreOtherPorts(t *testing.T) {
	now := time.Now().UTC()
	actions := []db.AssetEntryAction{
		{AssetID: 1, EntryKind: "network_service", EntryKey: "10.0.0.1:443/tcp", ActionType: "refresh_service_fingerprint", Result: "success_no_new_info", ExecutedAt: now},
		{AssetID: 1, EntryKind: "network_service", EntryKey: "10.0.0.1:8443/tcp", ActionType: "refresh_service_fingerprint", Result: "blocked", ExecutedAt: now.Add(time.Minute)},
		{AssetID: 1, EntryKind: "", EntryKey: "", ActionType: "refresh_service_fingerprint", Result: "failed", ExecutedAt: now.Add(2 * time.Minute)},
	}
	got := priorityActionsForEntry(actions, "network_service", "10.0.0.1:443/tcp")
	action := got["refresh_service_fingerprint"]
	if action.Result != "success_no_new_info" || action.EntryKey != "10.0.0.1:443/tcp" {
		t.Fatalf("selected action=%+v, want exact entry success_no_new_info", action)
	}
	other := priorityActionsForEntry(actions, "network_service", "10.0.0.1:8443/tcp")
	if other["refresh_service_fingerprint"].Result != "blocked" {
		t.Fatalf("other port action=%+v, want blocked", other["refresh_service_fingerprint"])
	}
	fallback := priorityActionsForEntry(actions, "asset", "self")
	if fallback["refresh_service_fingerprint"].Result != "failed" {
		t.Fatalf("asset-wide fallback=%+v, want failed", fallback["refresh_service_fingerprint"])
	}
}
