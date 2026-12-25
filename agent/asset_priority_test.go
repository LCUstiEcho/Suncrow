package agent

import (
	"encoding/json"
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
	if candidate.PriorityScore == nil ||
		candidate.ScoreBasis != "risk_backed" || candidate.PriorityBand == "insufficient_data" {
		t.Fatalf("risk-only candidate score=%s band=%s basis=%s, want numeric risk_backed score", priorityScoreValue(candidate.PriorityScore), candidate.PriorityBand, candidate.ScoreBasis)
	}
	riskOnly := *candidate.PriorityScore
	if math.Abs(priorityComponentRating(candidate.ScoreComponents, "weakness")-3.2) > 0.01 || len(candidate.EvidenceRiskSignals) != 1 {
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
	if *candidate.PriorityScore <= riskOnly {
		t.Fatalf("adding current exposure lowered the score from %.3f to %.3f", riskOnly, *candidate.PriorityScore)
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

func TestScorePriorityEntryWithoutWeaknessIsInspectionOnly(t *testing.T) {
	now := time.Now().UTC()
	asset := &db.Asset{ID: 2, Type: "subdomain", Domain: "plain.example.test"}
	candidate := scorePriorityEntry(asset, asset.Domain, nil, nil, nil, observedAssetPriorityProducts(asset))
	applyPriorityObservedExposure(&candidate, priorityObservedExposure{
		Rating: 3, Applicable: true, ObservedAt: now, Reason: "test exposure",
	})
	if candidate.PriorityScore == nil || *candidate.PriorityScore <= 0 || *candidate.PriorityScore >= 59 ||
		candidate.ScoreBasis != "inspection_only" || candidate.PriorityBand == "high" || candidate.PriorityBand == "critical" {
		t.Fatalf("exposure-only candidate score=%s band=%s basis=%s, want an inspection_only score below the ceiling", priorityScoreValue(candidate.PriorityScore), candidate.PriorityBand, candidate.ScoreBasis)
	}
	if !priorityComponentApplicable(candidate.ScoreComponents, "inspection_value") ||
		priorityComponentNormalized(candidate.ScoreComponents, "inspection_value") <= 0 {
		t.Fatalf("inspection value not populated: %+v", candidate.ScoreComponents["inspection_value"])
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
	unverifiedValue := priorityComponentNormalized(candidate.ScoreComponents, "weakness")
	if unverifiedValue <= 0 || unverifiedValue > 0.85 {
		t.Fatalf("finding without a server proof must stay capped at 0.85, got %v", unverifiedValue)
	}

	proven := selfReported
	proven.FindingID = 2
	proven.ProofVerified = true
	candidate = scorePriorityEntry(asset, asset.URL, []db.AssetPriorityFinding{proven}, nil, nil, nil)
	if !candidate.NeedsFindingReview {
		t.Fatalf("server-verified finding must still trigger finding review: %+v", candidate)
	}
	if verifiedValue := priorityComponentNormalized(candidate.ScoreComponents, "weakness"); verifiedValue <= unverifiedValue || verifiedValue < 0.99 {
		t.Fatalf("server-verified finding must outrank the unverified value (%.3f vs %.3f)", verifiedValue, unverifiedValue)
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
	if generic.PriorityScore == nil || *generic.PriorityScore <= 0 || *generic.PriorityScore >= float64(assetPriorityInspectionOnlyCap) ||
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

func TestPriorityV4BoundedBranches(t *testing.T) {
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
	if *inspectionOnly.PriorityScore >= float64(assetPriorityInspectionOnlyCap) || inspectionOnly.PriorityBand == "high" || inspectionOnly.PriorityBand == "critical" {
		t.Fatalf("inspection-only escaped ceiling: score=%s band=%s", priorityScoreValue(inspectionOnly.PriorityScore), inspectionOnly.PriorityBand)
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
	baseline := scorePriorityEntry(asset, asset.Domain, nil, nil, nil, nil)
	applyPriorityInspectionValue(&baseline, false, false, nil)
	baselineInspection := priorityComponentNormalized(baseline.ScoreComponents, "inspection_value")
	action := db.AssetEntryAction{AssetID: asset.ID, ActionType: "review_profile_gaps", Result: "success_no_new_info", ExecutedAt: now.Add(-time.Hour)}
	applyPriorityInspectionValue(&candidate, false, false, map[string]db.AssetEntryAction{"review_profile_gaps": action})
	if candidate.cooldownUntil == nil || !strings.Contains(candidate.cooldownNote, "cooldown until") {
		t.Fatalf("cooldown not applied: until=%v note=%q", candidate.cooldownUntil, candidate.cooldownNote)
	}
	if cooled := priorityComponentNormalized(candidate.ScoreComponents, "inspection_value"); cooled >= baselineInspection {
		t.Fatalf("cooldown must lower inspection value: cooled=%.3f baseline=%.3f", cooled, baselineInspection)
	}
	breakdown, _ := candidate.ScoreComponents["inspection_value"].(map[string]any)["breakdown"].([]map[string]any)
	found := false
	for _, item := range breakdown {
		if item["factor"] == "no_information_cooldown" && item["multiplier"] == 0.35 {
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

func TestPriorityV4FixedDenominatorIsMonotonic(t *testing.T) {
	now := time.Now().UTC()
	asset := &db.Asset{ID: 201, Domain: "monotonic.example.test"}
	finding := db.AssetPriorityFinding{
		AssetID: asset.ID, FindingID: 1, Severity: "critical", Status: "confirmed", ProofVerified: true,
	}
	candidate := scorePriorityEntry(asset, asset.Domain, []db.AssetPriorityFinding{finding}, nil, nil, nil)
	if candidate.PriorityScore == nil {
		t.Fatal("verified critical finding must produce a numeric score")
	}
	base := *candidate.PriorityScore
	if base < 60 {
		t.Fatalf("verified critical finding alone should reach the high band, got %.2f", base)
	}
	applyPriorityObservedExposure(&candidate, priorityObservedExposure{
		Rating: 2, Applicable: true, ObservedAt: now, Reason: "direct HTTP observation",
	})
	withHTTP := *candidate.PriorityScore
	if withHTTP <= base {
		t.Fatalf("adding HTTP exposure lowered the score: %.3f -> %.3f", base, withHTTP)
	}
	applyPriorityObservedExposure(&candidate, priorityObservedExposure{
		Rating: 3, Applicable: true, ObservedAt: now, Reason: "open network service",
	})
	withService := *candidate.PriorityScore
	if withService <= withHTTP {
		t.Fatalf("stronger exposure lowered the score: %.3f -> %.3f", withHTTP, withService)
	}
	applyPriorityBusinessImpact(&candidate, map[string]db.AssetPriorityBusinessImpact{
		"201|asset|self": {Rating: 2, Rationale: "secondary system", UpdatedAt: now, ActorName: "tester"},
	})
	withImpact := *candidate.PriorityScore
	if withImpact <= withService {
		t.Fatalf("operator impact 2/5 lowered the score: %.3f -> %.3f", withService, withImpact)
	}
	applyPriorityBusinessImpact(&candidate, map[string]db.AssetPriorityBusinessImpact{
		"201|asset|self": {Rating: 1, Rationale: "lab asset", UpdatedAt: now, ActorName: "tester"},
	})
	if lowImpact := *candidate.PriorityScore; math.Abs(lowImpact-withService) > 1e-9 {
		t.Fatalf("operator impact 1/5 must be neutral: got %.3f want %.3f", lowImpact, withService)
	}
}

func TestPriorityV4InspectionOnlySpreadsBelowCeiling(t *testing.T) {
	now := time.Now().UTC()
	status := 200
	rich := &db.Asset{
		ID: 301, Type: "service", ServiceType: "http", URL: "https://rich.example.test",
		Domain: "rich.example.test", PageTitle: "Rich App", Technologies: []string{"nginx"},
		ServiceProduct: "nginx", ServiceVersion: "1.24.0", WebServer: "nginx/1.24.0",
	}
	richObservation := db.AssetHTTPDetail{
		AssetID: rich.ID, URL: rich.URL, FinalURL: rich.URL, StatusCode: &status,
		Server: "nginx/1.24.0", TLS: map[string]any{"fingerprint": "sha256:test"}, ObservedAt: now,
	}
	richCandidate := scorePriorityHTTPEntry(rich, richObservation, nil, nil, nil)

	sparse := &db.Asset{ID: 302, Type: "service", ServiceType: "http", URL: "https://sparse.example.test/admin", Domain: "sparse.example.test"}
	sparseObservation := db.AssetHTTPDetail{
		AssetID: sparse.ID, URL: sparse.URL, FinalURL: sparse.URL, StatusCode: &status, ObservedAt: now,
	}
	sparseCandidate := scorePriorityHTTPEntry(sparse, sparseObservation, nil, nil, nil)

	if richCandidate.PriorityScore == nil || sparseCandidate.PriorityScore == nil {
		t.Fatal("inspection-only candidates must keep a numeric score")
	}
	if *richCandidate.PriorityScore >= *sparseCandidate.PriorityScore {
		t.Fatalf("sparse admin surface should outrank a complete profile: rich=%.2f sparse=%.2f",
			*richCandidate.PriorityScore, *sparseCandidate.PriorityScore)
	}
	for _, candidate := range []priorityEntryCandidate{richCandidate, sparseCandidate} {
		if candidate.ScoreBasis != "inspection_only" {
			t.Fatalf("basis=%q want inspection_only", candidate.ScoreBasis)
		}
		if *candidate.PriorityScore >= float64(assetPriorityInspectionOnlyCap) {
			t.Fatalf("inspection-only score %.2f reached the ceiling", *candidate.PriorityScore)
		}
		if candidate.PriorityBand == "high" || candidate.PriorityBand == "critical" {
			t.Fatalf("inspection-only score %.2f reached band %s", *candidate.PriorityScore, candidate.PriorityBand)
		}
	}
	// The complete profile has no inspection gaps, so its inspection value is 0.
	if value := priorityComponentNormalized(richCandidate.ScoreComponents, "inspection_value"); value != 0 {
		t.Fatalf("complete profile inspection value=%.3f, want 0", value)
	}
}

func TestPriorityV4ExposureUsesFullNormalisedRange(t *testing.T) {
	now := time.Now().UTC()
	status := 200
	asset := &db.Asset{ID: 601, Type: "service", ServiceType: "http", URL: "https://exposure.example.test", Domain: "exposure.example.test"}
	observation := db.AssetHTTPDetail{AssetID: asset.ID, URL: asset.URL, FinalURL: asset.URL, StatusCode: &status, ObservedAt: now}
	httpCandidate := scorePriorityHTTPEntry(asset, observation, nil, nil, nil)
	exposure := httpCandidate.ScoreComponents["exposure"].(map[string]any)
	if got, _ := exposure["normalized"].(float64); math.Abs(got-2.0/3.0) > 1e-3 {
		t.Fatalf("HTTP exposure normalized=%.4f, want 2/3", got)
	}
	// inspection_only scales every contribution by its 59 point ceiling.
	if got, _ := exposure["contribution"].(float64); math.Abs(got-20.0*2.0/3.0*59.0/100.0) > 0.01 {
		t.Fatalf("HTTP exposure contribution=%.2f, want 20 x 2/3 x 59%%", got)
	}

	service := db.AssetServiceDetail{AssetID: 602, IP: "203.0.113.62", Port: 443, Protocol: "tcp", State: "open", LastSeen: now}
	serviceCandidate := scorePriorityServiceEntry(&db.Asset{ID: 602, IP: "203.0.113.62"}, service, nil, nil)
	exposure = serviceCandidate.ScoreComponents["exposure"].(map[string]any)
	if got, _ := exposure["normalized"].(float64); math.Abs(got-1) > 1e-9 {
		t.Fatalf("open-service exposure normalized=%.4f, want 1", got)
	}
	if got, _ := exposure["contribution"].(float64); math.Abs(got-20.0*59.0/100.0) > 0.01 {
		t.Fatalf("open-service exposure contribution=%.2f, want its full 20 point weight x 59%%", got)
	}
}

func TestPriorityV4InspectionValueRewardsActionableGaps(t *testing.T) {
	now := time.Now().UTC()
	status := 200
	sparse := &db.Asset{ID: 701, Type: "service", ServiceType: "http", URL: "https://sparse.example.test", Domain: "sparse.example.test"}
	observation := db.AssetHTTPDetail{AssetID: sparse.ID, URL: sparse.URL, FinalURL: sparse.URL, StatusCode: &status, ObservedAt: now}
	liveEndpoint := scorePriorityHTTPEntry(sparse, observation, nil, nil, nil)

	hostname := &db.Asset{ID: 702, Type: "subdomain", Domain: "bare.example.test"}
	bareHost := scorePriorityEntry(hostname, hostname.Domain, nil, nil, nil, nil)
	ip := &db.Asset{ID: 703, Type: "ip", IP: "203.0.113.70"}
	bareIP := scorePriorityEntry(ip, ip.IP, nil, nil, nil, nil)
	for _, candidate := range []priorityEntryCandidate{liveEndpoint, bareHost, bareIP} {
		if candidate.PriorityScore == nil || candidate.ScoreBasis != "inspection_only" {
			t.Fatalf("candidate %d score=%s basis=%s, want inspection_only", candidate.AssetID, priorityScoreValue(candidate.PriorityScore), candidate.ScoreBasis)
		}
	}
	if !(*liveEndpoint.PriorityScore > *bareHost.PriorityScore && *bareHost.PriorityScore > *bareIP.PriorityScore) {
		t.Fatalf("inspection ordering live=%.2f hostname=%.2f ip=%.2f, want live sparse endpoint > bare hostname > bare IP",
			*liveEndpoint.PriorityScore, *bareHost.PriorityScore, *bareIP.PriorityScore)
	}
	if live := priorityComponentNormalized(liveEndpoint.ScoreComponents, "inspection_value"); live <= 0.5 {
		t.Fatalf("live endpoint with an almost empty profile should have high inspection value, got %.3f", live)
	}
	if bare := priorityComponentNormalized(bareIP.ScoreComponents, "inspection_value"); bare >= 0.45 {
		t.Fatalf("unobserved IP should keep discounted inspection value, got %.3f", bare)
	}

	factors := func(candidate priorityEntryCandidate) map[string]float64 {
		out := map[string]float64{}
		breakdown, _ := candidate.ScoreComponents["inspection_value"].(map[string]any)["breakdown"].([]map[string]any)
		for _, row := range breakdown {
			factor, _ := row["factor"].(string)
			points, _ := row["points"].(float64)
			out[factor] = points
		}
		return out
	}
	liveFactors := factors(liveEndpoint)
	if liveFactors["unresolved_fingerprint"] != 15 || liveFactors["profile_gaps"] <= 40 {
		t.Fatalf("live sparse endpoint factors=%+v, want full profile gap weight and 15 unresolved-fingerprint points", liveFactors)
	}
	hostFactors := factors(bareHost)
	ipFactors := factors(bareIP)
	if hostFactors["named_locator"] != 5 || ipFactors["named_locator"] != 0 {
		t.Fatalf("named locator factor host=%.1f ip=%.1f, want 5 and 0", hostFactors["named_locator"], ipFactors["named_locator"])
	}
	if hostFactors["profile_gaps"] >= 0.6*liveFactors["profile_gaps"] {
		t.Fatalf("unobserved profile gap must be discounted: host=%.1f live=%.1f", hostFactors["profile_gaps"], liveFactors["profile_gaps"])
	}
}

func TestPriorityV4WeaknessSeverityAndCorroboration(t *testing.T) {
	now := time.Now().UTC()
	asset := &db.Asset{ID: 401, Domain: "weakness.example.test"}
	valueFor := func(findings ...db.AssetPriorityFinding) float64 {
		candidate := scorePriorityEntry(asset, asset.Domain, findings, nil, nil, nil)
		return priorityComponentNormalized(candidate.ScoreComponents, "weakness")
	}
	finding := func(id int64, severity string, verified bool) db.AssetPriorityFinding {
		return db.AssetPriorityFinding{
			AssetID: asset.ID, FindingID: id, Severity: severity, Status: "confirmed", ProofVerified: verified,
		}
	}
	verifiedCritical := valueFor(finding(1, "critical", true))
	verifiedHigh := valueFor(finding(1, "high", true))
	verifiedMedium := valueFor(finding(1, "medium", true))
	unverifiedCritical := valueFor(finding(1, "critical", false))
	unverifiedMedium := valueFor(finding(1, "medium", false))
	if !(verifiedCritical > verifiedHigh && verifiedHigh > verifiedMedium) {
		t.Fatalf("verified severities collapsed: critical=%.3f high=%.3f medium=%.3f", verifiedCritical, verifiedHigh, verifiedMedium)
	}
	if unverifiedCritical >= verifiedCritical || unverifiedCritical >= verifiedHigh {
		t.Fatalf("unverified critical=%.3f should stay below verified critical=%.3f and verified high=%.3f",
			unverifiedCritical, verifiedCritical, verifiedHigh)
	}
	if unverifiedCritical <= verifiedMedium || unverifiedMedium >= verifiedMedium {
		t.Fatalf("verification must lift the same severity: unverified medium=%.3f verified medium=%.3f unverified critical=%.3f",
			unverifiedMedium, verifiedMedium, unverifiedCritical)
	}
	capped := valueFor(finding(1, "medium", true), finding(2, "low", true), finding(3, "low", true), finding(4, "low", true))
	if math.Abs(capped-0.8) > 1e-9 {
		t.Fatalf("corroboration bonus should cap at two supporting items (0.800), got %.3f", capped)
	}

	signal := db.AssetPriorityRiskSignal{
		AssetID: asset.ID, CVEID: "CVE-TEST-DEDUPE", Severity: "high",
		CPEs: []string{"cpe:2.3:a:craft-cms:craft-cms:*:*:*:*:*:*:*"}, UpdatedAt: now,
	}
	products := observedAssetPriorityProducts(&db.Asset{Technologies: []string{"Craft CMS"}})
	once := scorePriorityEntry(asset, asset.Domain, nil, nil, []db.AssetPriorityRiskSignal{signal}, products)
	twice := scorePriorityEntry(asset, asset.Domain, nil, nil, []db.AssetPriorityRiskSignal{signal, signal}, products)
	if priorityComponentNormalized(once.ScoreComponents, "weakness") != priorityComponentNormalized(twice.ScoreComponents, "weakness") {
		t.Fatalf("duplicate risk signal changed weakness: once=%.4f twice=%.4f",
			priorityComponentNormalized(once.ScoreComponents, "weakness"),
			priorityComponentNormalized(twice.ScoreComponents, "weakness"))
	}
}

func TestPriorityV3ReplayConfigKeepsLegacyCap(t *testing.T) {
	now := time.Now().UTC()
	v3 := AssetPriorityV3ModelConfig()
	asset := &db.Asset{ID: 501, Domain: "replay.example.test"}
	candidate := scorePriorityEntry(asset, asset.Domain, nil, nil, nil, observedAssetPriorityProducts(asset), v3)
	applyPriorityObservedExposure(&candidate, priorityObservedExposure{
		Rating: 3, Applicable: true, ObservedAt: now, Reason: "test exposure",
	}, v3)
	if candidate.ScoreBasis != "inspection_only" || candidate.PriorityScore == nil ||
		math.Abs(*candidate.PriorityScore-float64(assetPriorityInspectionOnlyCap)) > 0.001 {
		t.Fatalf("v3 replay score=%s basis=%s, want the legacy capped 59", priorityScoreValue(candidate.PriorityScore), candidate.ScoreBasis)
	}
}

func TestPriorityV4ModelConfigValidation(t *testing.T) {
	cfg := DefaultAssetPriorityModelConfig()
	if cfg.Algorithm != assetPriorityAlgorithmBoundedV4 || cfg.ModelVersion != assetPriorityModelVersion {
		t.Fatalf("default config algorithm=%q version=%q", cfg.Algorithm, cfg.ModelVersion)
	}
	for branch, weights := range cfg.Weights {
		sum := 0
		for _, value := range weights {
			sum += value
		}
		if sum != 100 {
			t.Fatalf("default weights.%s sum=%d, want 100", branch, sum)
		}
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseAssetPriorityModelConfig("asset-priority-v4-test", raw)
	if err != nil {
		t.Fatalf("default v4 config rejected: %v", err)
	}
	if parsed.InspectionOnlyCap != 59 || parsed.Weights["inspection_only"]["inspection_value"] != 65 {
		t.Fatalf("parsed v4 config=%+v", parsed)
	}
	partial, err := ParseAssetPriorityModelConfig("partial-v4", json.RawMessage(`{"algorithm":"bounded_v4","inspection_only_cap":42}`))
	if err != nil {
		t.Fatalf("partial v4 config: %v", err)
	}
	if partial.Weights["risk_backed"]["weakness"] != 60 || partial.InspectionOnlyCap != 42 {
		t.Fatalf("partial v4 defaults not filled: %+v", partial)
	}
	badWeights := DefaultAssetPriorityModelConfig()
	badWeights.Weights["risk_backed"]["weakness"] = 50
	if _, err := ParseAssetPriorityModelConfig("bad-v4-weights", mustPriorityConfigJSON(t, badWeights)); err == nil {
		t.Fatal("v4 weights that do not sum to 100 must be rejected")
	}
	badCap := DefaultAssetPriorityModelConfig()
	badCap.InspectionOnlyCap = 60
	badCapJSON, _ := json.Marshal(badCap)
	if _, err := ParseAssetPriorityModelConfig("bad-v4-cap", badCapJSON); err == nil {
		t.Fatal("v4 inspection cap at the high-band threshold must be rejected")
	}
}

func TestPriorityConfidenceCoversAllLocatableEntries(t *testing.T) {
	now := time.Now().UTC()
	status := 200
	asset := &db.Asset{
		ID: 601, Type: "service", ServiceType: "http",
		URL: "https://confidence.example.test", Domain: "confidence.example.test",
		PageTitle: "Confidence App", Technologies: []string{"nginx"},
		ServiceProduct: "nginx", ServiceVersion: "1.24.0",
		WebServer: "nginx/1.24.0", TLS: []byte(`{"issuer":"test"}`),
	}
	observation := db.AssetHTTPDetail{
		AssetID: asset.ID, URL: asset.URL, FinalURL: asset.URL, StatusCode: &status,
		Server: "nginx/1.24.0", TLS: map[string]any{"issuer": "test"}, ObservedAt: now,
	}

	// HTTP entry: no scan candidates and no weakness evidence must still get
	// an independent confidence value.
	httpCandidate := scorePriorityHTTPEntry(asset, observation, nil, nil, nil)
	if httpCandidate.ScoreBasis != "inspection_only" {
		t.Fatalf("expected inspection_only basis, got %q", httpCandidate.ScoreBasis)
	}
	if httpCandidate.Confidence == nil || *httpCandidate.Confidence <= 0 || *httpCandidate.Confidence > 100 {
		t.Fatalf("inspection_only HTTP confidence=%v, want 0-100", httpCandidate.Confidence)
	}
	component, ok := httpCandidate.ScoreComponents["confidence"].(map[string]any)
	if !ok {
		t.Fatalf("confidence component missing: %#v", httpCandidate.ScoreComponents["confidence"])
	}
	factors, ok := component["factors"].(map[string]any)
	if !ok || len(factors) != 4 {
		t.Fatalf("confidence factors=%#v, want four factors", factors)
	}

	// Asset-level entries previously never called the confidence helper.
	assetCandidate := buildAssetPriorityCandidate(priorityAssetCandidateInput{
		asset: asset, label: asset.Domain, httpDetail: observation, hasHTTPDetail: true,
		businessImpact: map[string]db.AssetPriorityBusinessImpact{},
		options:        priorityEvaluationOptions{},
	}, DefaultAssetPriorityModelConfig())
	if assetCandidate.Confidence == nil {
		t.Fatal("asset-level entry must receive confidence when it has a locator")
	}

	// A candidate without any usable locator must keep confidence empty.
	unlocated := scorePriorityEntry(&db.Asset{ID: 602}, "", nil, nil, nil, nil)
	if unlocated.Confidence != nil {
		t.Fatalf("unlocated entry confidence=%v, want nil", *unlocated.Confidence)
	}
}

func TestPriorityConfidenceTracksEvidenceStrengthAndFreshness(t *testing.T) {
	now := time.Now().UTC()
	status := 200
	asset := &db.Asset{
		ID: 603, Type: "service", ServiceType: "http",
		URL: "https://strength.example.test", Domain: "strength.example.test",
		PageTitle: "Strength App", Technologies: []string{"nginx"},
		ServiceProduct: "nginx", ServiceVersion: "1.24.0",
		WebServer: "nginx/1.24.0", TLS: []byte(`{"issuer":"test"}`),
	}
	observation := db.AssetHTTPDetail{
		AssetID: asset.ID, URL: asset.URL, FinalURL: asset.URL, StatusCode: &status,
		Server: "nginx/1.24.0", TLS: map[string]any{"issuer": "test"}, ObservedAt: now,
	}
	base := scorePriorityHTTPEntry(asset, observation, nil, nil, nil)
	unverifiedFinding := db.AssetPriorityFinding{
		AssetID: asset.ID, FindingID: 1, Severity: "high", Status: "confirmed",
		ProofVerified: false, CreatedAt: now,
	}
	unverified := scorePriorityHTTPEntry(asset, observation, nil, []db.AssetPriorityFinding{unverifiedFinding}, nil)
	verifiedFinding := unverifiedFinding
	verifiedFinding.FindingID = 2
	verifiedFinding.ProofVerified = true
	verified := scorePriorityHTTPEntry(asset, observation, nil, []db.AssetPriorityFinding{verifiedFinding}, nil)
	confirmedCandidate := db.AssetPriorityScanCandidate{
		AssetID: asset.ID, CandidateID: 10, Severity: "high", State: "confirmed", CreatedAt: now,
	}
	withCandidate := scorePriorityHTTPEntry(asset, observation, []db.AssetPriorityScanCandidate{confirmedCandidate},
		[]db.AssetPriorityFinding{verifiedFinding}, nil)
	if base.Confidence == nil || unverified.Confidence == nil || verified.Confidence == nil || withCandidate.Confidence == nil {
		t.Fatalf("confidence missing: base=%v unverified=%v verified=%v candidate=%v",
			base.Confidence, unverified.Confidence, verified.Confidence, withCandidate.Confidence)
	}
	if *base.Confidence >= *unverified.Confidence ||
		*unverified.Confidence >= *verified.Confidence ||
		*verified.Confidence >= *withCandidate.Confidence {
		t.Fatalf("confidence did not increase with evidence strength: base=%.1f unverified=%.1f verified=%.1f candidate=%.1f",
			*base.Confidence, *unverified.Confidence, *verified.Confidence, *withCandidate.Confidence)
	}

	// Stale evidence lowers both direct-observation coverage and freshness.
	oldObservation := observation
	oldObservation.ObservedAt = now.Add(-20 * 24 * time.Hour)
	stale := scorePriorityHTTPEntry(asset, oldObservation, nil, []db.AssetPriorityFinding{verifiedFinding}, nil)
	if stale.Confidence == nil || *stale.Confidence >= *verified.Confidence {
		t.Fatalf("stale confidence=%v, want lower than fresh %.1f", stale.Confidence, *verified.Confidence)
	}

	// Confidence must remain independent from the priority score.
	before := *verified.PriorityScore
	setPriorityEvidenceConfidence(&verified, true)
	if verified.PriorityScore == nil || *verified.PriorityScore != before {
		t.Fatalf("confidence calculation changed priority score: before=%.4f after=%s", before, priorityScoreValue(verified.PriorityScore))
	}
}
