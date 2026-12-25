package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/LCUstiEcho/suncrow/db"
)

const (
	assetPriorityModelVersion        = "asset-priority-v4"
	assetPriorityProfileModelVersion = "asset-profile-v2"
	assetPriorityInspectionOnlyCap   = 59
	// assetPriorityExposureMaxRating is the highest exposure strength the model
	// can award: 0 none, 2 directly observed HTTP response, 3 open network
	// service. v4 normalises exposure by this maximum so the component spans the
	// full 0-1 range used by the fixed-denominator weights.
	assetPriorityExposureMaxRating = 3

	priorityHTTPFreshnessWindow          = 7 * 24 * time.Hour
	priorityServiceFreshnessWindow       = 7 * 24 * time.Hour
	priorityScanCandidateFreshnessWindow = 14 * 24 * time.Hour
	priorityRiskSignalFreshnessWindow    = 30 * 24 * time.Hour
	priorityHTTPNoInfoCooldown           = 3 * 24 * time.Hour
	priorityServiceNoInfoCooldown        = 7 * 24 * time.Hour
	priorityProfileNoInfoCooldown        = 7 * 24 * time.Hour
)

// AssetPriorityModelVersion is the model identifier written to score rows and
// used by the server worker to detect assets that need a post-deploy backfill.
func AssetPriorityModelVersion() string {
	return assetPriorityModelVersion
}

type priorityEntryCandidate struct {
	AssetID              int64                     `json:"asset_id"`
	ScoreID              *int64                    `json:"score_id,omitempty"`
	EntryKind            string                    `json:"entry_kind"`
	EntryKey             string                    `json:"entry_key"`
	EligibilityStatus    string                    `json:"eligibility_status"`
	TaskFit              string                    `json:"task_fit"`
	BlockReason          string                    `json:"block_reason,omitempty"`
	CoverageState        string                    `json:"coverage_state"`
	NextAction           string                    `json:"next_action"`
	Label                string                    `json:"label"`
	PriorityScore        *float64                  `json:"priority_score"`
	PriorityBand         string                    `json:"priority_band"`
	ScoreBasis           string                    `json:"score_basis"`
	EffectiveScore       *float64                  `json:"effective_score"`
	EffectiveBand        string                    `json:"effective_band"`
	Feedback             *db.AssetPriorityFeedback `json:"feedback,omitempty"`
	Confidence           *float64                  `json:"confidence"`
	ConfidenceNote       string                    `json:"confidence_note"`
	ScoreStatus          string                    `json:"score_status"`
	ProfileCompleteness  int                       `json:"profile_completeness"`
	ProfileStatus        string                    `json:"profile_status"`
	MissingProfile       []string                  `json:"missing_profile_fields"`
	ScoreComponents      map[string]any            `json:"score_components"`
	EvidenceFindingIDs   []int64                   `json:"evidence_finding_ids,omitempty"`
	EvidenceFindings     []map[string]any          `json:"evidence_findings,omitempty"`
	EvidenceCandidateIDs []int64                   `json:"evidence_scan_candidate_ids,omitempty"`
	EvidenceCandidates   []map[string]any          `json:"evidence_scan_candidates,omitempty"`
	EvidenceRiskSignals  []map[string]any          `json:"evidence_risk_intel,omitempty"`
	NeedsFindingReview   bool                      `json:"needs_finding_review"`
	NeedsRefresh         bool                      `json:"needs_refresh"`
	NeedsRotation        bool                      `json:"needs_rotation"`
	SelectionReason      string                    `json:"selection_reason"`
	RecommendedActions   []map[string]any          `json:"recommended_actions"`
	EvidenceObservedAt   *time.Time                `json:"-"`
	locatable            bool
	cooldownNote         string
	cooldownUntil        *time.Time
}

// RecomputePriorityEntries exposes the deterministic, non-network scoring
// pass to the task-scoped operator API. All candidate data still comes from
// the current approved task scope enforced by the DB query.
func RecomputePriorityEntries(
	ctx context.Context,
	assetStore *db.AssetStore,
	taskID int64,
	ts *db.ExplorationStore,
	trafficChecker func(ctx context.Context, taskID int64, trafficID string) (bool, error),
) (json.RawMessage, error) {
	if assetStore == nil || taskID <= 0 {
		return nil, fmt.Errorf("asset store and task context are required")
	}
	tool := (&ToolSet{as: assetStore, taskID: taskID, ts: ts, taskTrafficChecker: trafficChecker}).listPriorityEntries()
	result, err := tool.Call(ctx, json.RawMessage(`{"limit":20}`), nil)
	if err != nil {
		return nil, err
	}
	if result.IsError {
		if len(result.Content) > 0 {
			return nil, fmt.Errorf("%s", result.Content[0].Text)
		}
		return nil, fmt.Errorf("priority recomputation failed")
	}
	if len(result.Content) == 0 || result.Content[0].Text == "" {
		return nil, fmt.Errorf("priority recomputation returned no result")
	}
	return json.RawMessage(result.Content[0].Text), nil
}

// GlobalAssetPriorityRefreshResult summarizes a task-independent recompute
// over the selected company inventory.
type GlobalAssetPriorityRefreshResult struct {
	ModelVersion string    `json:"model_version"`
	AssetCount   int       `json:"asset_count"`
	EntryCount   int       `json:"entry_count"`
	UpdatedAt    time.Time `json:"updated_at"`
}

var ErrAssetPriorityNotFound = errors.New("asset priority not found")

// RecomputeGlobalAssetPriorities refreshes the persisted entry-priority field
// for external assets in the selected company inventory. It reads only stored
// evidence and never requires or mutates a task.
func RecomputeGlobalAssetPriorities(
	ctx context.Context,
	assetStore *db.AssetStore,
	companyID *int64,
	unassigned bool,
) (*GlobalAssetPriorityRefreshResult, error) {
	if assetStore == nil {
		return nil, fmt.Errorf("asset store is required")
	}
	const pageSize = 200
	modelVersion, err := ActiveAssetPriorityModelVersion(assetStore)
	if err != nil {
		return nil, fmt.Errorf("load active priority model: %w", err)
	}
	result := &GlobalAssetPriorityRefreshResult{ModelVersion: modelVersion}
	for offset := 0; ; offset += pageSize {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		page, total, err := assetStore.ListGlobalAssetPriorityInventory(companyID, unassigned, pageSize, offset)
		if err != nil {
			return nil, fmt.Errorf("load priority inventory: %w", err)
		}
		if len(page) == 0 {
			break
		}
		ids := make([]int64, 0, len(page))
		labels := make(map[int64]string, len(page))
		for _, item := range page {
			ids = append(ids, item.ID)
			labels[item.ID] = item.Label
		}
		assets, err := assetStore.GetByIDs(ids)
		if err != nil {
			return nil, fmt.Errorf("load inventory asset details: %w", err)
		}
		candidates, err := evaluatePriorityAssets(ctx, assetStore, assets, labels, priorityEvaluationOptions{triggerReason: "inventory_refresh"})
		if err != nil {
			return nil, err
		}
		result.AssetCount += len(assets)
		result.EntryCount += len(candidates)
		if offset+len(page) >= total {
			break
		}
	}
	result.UpdatedAt = time.Now().UTC()
	return result, nil
}

// RecomputeGlobalAssetPriorityByID refreshes the task-independent priority
// field for a single external asset. It reads stored evidence only.
func RecomputeGlobalAssetPriorityByID(
	ctx context.Context,
	assetStore *db.AssetStore,
	assetID int64,
) (*GlobalAssetPriorityRefreshResult, error) {
	return RecomputeGlobalAssetPriorityByIDWithReason(ctx, assetStore, assetID, "manual_refresh")
}

// RecomputeGlobalAssetPriorityByIDWithReason persists the evidence reason in
// the score history for worker-driven incremental recomputes.
func RecomputeGlobalAssetPriorityByIDWithReason(
	ctx context.Context,
	assetStore *db.AssetStore,
	assetID int64,
	triggerReason string,
) (*GlobalAssetPriorityRefreshResult, error) {
	if assetStore == nil {
		return nil, fmt.Errorf("asset store is required")
	}
	if assetID <= 0 {
		return nil, ErrAssetPriorityNotFound
	}
	item, err := assetStore.GetGlobalAssetPriorityInventoryAsset(assetID)
	if err != nil {
		return nil, fmt.Errorf("load priority inventory asset: %w", err)
	}
	if item == nil {
		return nil, ErrAssetPriorityNotFound
	}
	assets, err := assetStore.GetByIDs([]int64{assetID})
	if err != nil {
		return nil, fmt.Errorf("load asset details: %w", err)
	}
	if len(assets) == 0 {
		return nil, ErrAssetPriorityNotFound
	}
	labels := map[int64]string{item.ID: item.Label}
	candidates, err := evaluatePriorityAssets(ctx, assetStore, assets, labels, priorityEvaluationOptions{triggerReason: triggerReason})
	if err != nil {
		return nil, err
	}
	modelVersion, err := ActiveAssetPriorityModelVersion(assetStore)
	if err != nil {
		return nil, fmt.Errorf("load active priority model: %w", err)
	}
	return &GlobalAssetPriorityRefreshResult{
		ModelVersion: modelVersion,
		AssetCount:   len(assets),
		EntryCount:   len(candidates),
		UpdatedAt:    time.Now().UTC(),
	}, nil
}

type priorityEvaluationOptions struct {
	taskScoped      bool
	refreshByAsset  map[int64]bool
	rotationByAsset map[int64]bool
	triggerReason   string
	// findingProof reports whether a finding has a server-verified claim-level
	// proof in the current task. nil means no verifier is available (for
	// example the task-independent inventory recompute), in which case no
	// finding is treated as verified.
	findingProof func(ctx context.Context, findingID int64) (bool, error)
}

type priorityAssetCandidateInput struct {
	asset          *db.Asset
	label          string
	findings       []db.AssetPriorityFinding
	scanCandidates []db.AssetPriorityScanCandidate
	riskSignals    []db.AssetPriorityRiskSignal
	httpDetail     db.AssetHTTPDetail
	hasHTTPDetail  bool
	services       []db.AssetServiceDetail
	actions        []db.AssetEntryAction
	businessImpact map[string]db.AssetPriorityBusinessImpact
	options        priorityEvaluationOptions
}

func buildAssetPriorityCandidate(in priorityAssetCandidateInput, cfg AssetPriorityModelConfig) priorityEntryCandidate {
	asset := in.asset
	assetSnapshot := *asset
	// The legacy assets row does not retain per-field observation times.
	// Only a current structured HTTP observation may contribute status.
	assetSnapshot.StatusCode = nil
	if in.hasHTTPDetail && in.httpDetail.StatusCode != nil && priorityHTTPObservationIsCurrent(in.httpDetail.ObservedAt, cfg) {
		assetSnapshot.StatusCode = in.httpDetail.StatusCode
		if strings.TrimSpace(assetSnapshot.WebServer) == "" {
			assetSnapshot.WebServer = in.httpDetail.Server
		}
	}
	observedProducts := observedAssetPriorityProducts(asset)
	if in.hasHTTPDetail && priorityHTTPObservationIsCurrent(in.httpDetail.ObservedAt, cfg) {
		observedProducts = append(observedProducts, observedHTTPPriorityProducts(in.httpDetail)...)
	}
	for _, service := range in.services {
		if priorityServiceObservationIsCurrent(service.LastSeen, cfg) {
			observedProducts = append(observedProducts, observedServicePriorityProducts(service)...)
		}
	}
	riskSignals := currentPriorityRiskSignals(in.riskSignals, cfg)
	httpCurrent := in.hasHTTPDetail && priorityHTTPObservationIsCurrent(in.httpDetail.ObservedAt, cfg)
	httpStale := in.hasHTTPDetail && !httpCurrent
	serviceCurrent, serviceStale := false, false
	for _, service := range in.services {
		if priorityServiceObservationIsCurrent(service.LastSeen, cfg) {
			serviceCurrent = true
		} else {
			serviceStale = true
		}
	}
	candidate := scorePriorityEntry(&assetSnapshot, in.label, in.findings, in.scanCandidates, riskSignals, observedProducts, cfg)
	exposure := assetPriorityExposure(in.httpDetail, in.hasHTTPDetail, in.services, cfg)
	applyPriorityObservedExposure(&candidate, exposure, cfg)
	candidate.NeedsRefresh = in.options.refreshByAsset[asset.ID]
	candidate.NeedsRotation = in.options.rotationByAsset[asset.ID] && !candidate.NeedsFindingReview && !candidate.NeedsRefresh
	candidate.EntryKind = "asset"
	candidate.EntryKey = "self"
	candidate.EvidenceObservedAt = latestPriorityEvidence(in.findings, in.scanCandidates)
	if exposure.Applicable {
		candidate.EvidenceObservedAt = latestPriorityTime(candidate.EvidenceObservedAt, exposure.ObservedAt)
	}
	for _, signal := range riskSignals {
		candidate.EvidenceObservedAt = latestPriorityTime(candidate.EvidenceObservedAt, signal.UpdatedAt)
	}
	if cfg.Algorithm == assetPriorityAlgorithmBoundedV4 {
		if httpStale {
			candidate.MissingProfile = appendPriorityUnique(candidate.MissingProfile, "http_observation_stale")
		}
		if serviceStale {
			candidate.MissingProfile = appendPriorityUnique(candidate.MissingProfile, "service_observation_stale")
		}
		switch {
		case httpStale || serviceStale:
			candidate.ProfileStatus = "stale"
		case candidate.ProfileCompleteness == 100:
			candidate.ProfileStatus = "current"
		default:
			candidate.ProfileStatus = "incomplete"
		}
	}
	applyPriorityBusinessImpact(&candidate, in.businessImpact, cfg)
	hasDirectObservation := httpCurrent || serviceCurrent
	applyPriorityInspectionValue(&candidate,
		hasDirectObservation,
		len(in.scanCandidates) > 0,
		priorityActionsForEntry(in.actions, candidate.EntryKind, candidate.EntryKey), cfg)
	setAssetPrioritySelectionReason(&candidate, exposure)
	setPriorityEvidenceConfidence(&candidate, hasDirectObservation)
	return candidate
}

func buildHTTPPriorityCandidate(in priorityAssetCandidateInput, cfg AssetPriorityModelConfig) priorityEntryCandidate {
	matchedScan := matchingHTTPScanCandidates(in.httpDetail, in.scanCandidates, cfg)
	riskSignals := currentPriorityRiskSignals(in.riskSignals, cfg)
	candidate := scorePriorityHTTPEntry(in.asset, in.httpDetail, matchedScan,
		priorityFindingsForHTTP(in.asset, in.httpDetail, in.findings), riskSignals, cfg)
	candidate.NeedsRefresh = in.options.refreshByAsset[in.asset.ID]
	candidate.NeedsRotation = in.options.rotationByAsset[in.asset.ID] && !candidate.NeedsRefresh
	applyPriorityBusinessImpact(&candidate, in.businessImpact, cfg)
	applyPriorityInspectionValue(&candidate, priorityHTTPObservationIsCurrent(in.httpDetail.ObservedAt, cfg),
		len(matchedScan) > 0,
		priorityActionsForEntry(in.actions, candidate.EntryKind, candidate.EntryKey), cfg)
	appendPriorityCooldownNote(&candidate)
	return candidate
}

func buildServicePriorityCandidate(in priorityAssetCandidateInput, service db.AssetServiceDetail, cfg AssetPriorityModelConfig) priorityEntryCandidate {
	matchedScan := matchingServiceScanCandidates(service, in.asset, in.scanCandidates, cfg)
	riskSignals := matchingServiceRiskSignals(service, in.riskSignals, cfg)
	candidate := scorePriorityServiceEntryWithConfig(in.asset, service, matchedScan, riskSignals,
		priorityFindingsForService(in.asset, service, in.findings), cfg)
	candidate.NeedsRefresh = in.options.refreshByAsset[in.asset.ID]
	candidate.NeedsRotation = in.options.rotationByAsset[in.asset.ID] && !candidate.NeedsRefresh
	applyPriorityBusinessImpact(&candidate, in.businessImpact, cfg)
	applyPriorityInspectionValue(&candidate, priorityServiceObservationIsCurrent(service.LastSeen, cfg),
		len(matchedScan) > 0,
		priorityActionsForEntry(in.actions, candidate.EntryKind, candidate.EntryKey), cfg)
	appendPriorityCooldownNote(&candidate)
	return candidate
}

// evaluatePriorityAssets is the shared scoring path for the task-independent
// asset field and the task-scoped Planner queue. Task-specific eligibility,
// coverage and ranking are applied only when taskScoped is true.
func evaluatePriorityAssets(
	ctx context.Context,
	assetStore *db.AssetStore,
	assets []*db.Asset,
	labels map[int64]string,
	options priorityEvaluationOptions,
) ([]priorityEntryCandidate, error) {
	if len(assets) == 0 {
		return []priorityEntryCandidate{}, nil
	}
	ids := make([]int64, 0, len(assets))
	for _, asset := range assets {
		if asset != nil && asset.ID > 0 {
			ids = append(ids, asset.ID)
		}
	}
	if len(ids) == 0 {
		return []priorityEntryCandidate{}, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	findingRows, err := assetStore.AssetPriorityFindings(ids)
	if err != nil {
		return nil, fmt.Errorf("load finding evidence: %w", err)
	}
	if options.findingProof != nil {
		for i := range findingRows {
			proven, err := options.findingProof(ctx, findingRows[i].FindingID)
			if err != nil {
				return nil, fmt.Errorf("verify finding %d proof: %w", findingRows[i].FindingID, err)
			}
			if proven && !findingRows[i].ProofVerified {
				if err := assetStore.RecordAssetPriorityFindingProof(findingRows[i].FindingID, 0, "server_task_proof"); err != nil {
					return nil, fmt.Errorf("persist finding %d proof: %w", findingRows[i].FindingID, err)
				}
			}
			findingRows[i].ProofVerified = findingRows[i].ProofVerified || proven
		}
	}
	findingsByAsset := make(map[int64][]db.AssetPriorityFinding)
	for _, finding := range findingRows {
		findingsByAsset[finding.AssetID] = append(findingsByAsset[finding.AssetID], finding)
	}
	candidateRows, err := assetStore.AssetPriorityScanCandidates(ids)
	if err != nil {
		return nil, fmt.Errorf("load scanner candidate evidence: %w", err)
	}
	candidatesByAsset := make(map[int64][]db.AssetPriorityScanCandidate)
	for _, candidate := range candidateRows {
		candidatesByAsset[candidate.AssetID] = append(candidatesByAsset[candidate.AssetID], candidate)
	}
	httpByAsset, err := assetStore.AssetPriorityHTTPDetails(ids)
	if err != nil {
		return nil, fmt.Errorf("load HTTP observations: %w", err)
	}
	servicesByAsset, err := assetStore.AssetPriorityServices(ids)
	if err != nil {
		return nil, fmt.Errorf("load network service observations: %w", err)
	}
	riskRows, err := assetStore.AssetPriorityRiskSignals(ids)
	if err != nil {
		return nil, fmt.Errorf("load matched risk intelligence: %w", err)
	}
	riskByAsset := make(map[int64][]db.AssetPriorityRiskSignal)
	for _, signal := range riskRows {
		riskByAsset[signal.AssetID] = append(riskByAsset[signal.AssetID], signal)
	}
	businessImpactByEntry, err := assetStore.AssetPriorityBusinessImpacts(ids)
	if err != nil {
		return nil, fmt.Errorf("load operator business-impact labels: %w", err)
	}
	actionRows, err := assetStore.LatestAssetEntryActions(ids)
	if err != nil {
		return nil, fmt.Errorf("load entry action history: %w", err)
	}
	actionsByAsset := make(map[int64][]db.AssetEntryAction)
	for _, action := range actionRows {
		actionsByAsset[action.AssetID] = append(actionsByAsset[action.AssetID], action)
	}
	activeCfg, shadowCfg, err := loadPriorityModelConfigs(assetStore)
	if err != nil {
		return nil, err
	}
	candidates := make([]priorityEntryCandidate, 0, len(assets))
	shadowCandidates := make([]*priorityEntryCandidate, 0, len(assets))
	for _, asset := range assets {
		if asset == nil {
			continue
		}
		assetFindings := findingsByAsset[asset.ID]
		assetScanCandidates := candidatesByAsset[asset.ID]
		httpDetail, hasHTTPDetail := httpByAsset[asset.ID]
		assetServices := servicesByAsset[asset.ID]
		rawRiskSignals := riskByAsset[asset.ID]
		assetActions := actionsByAsset[asset.ID]
		assetInput := priorityAssetCandidateInput{
			asset: asset, label: labels[asset.ID], findings: assetFindings,
			scanCandidates: assetScanCandidates, riskSignals: rawRiskSignals,
			httpDetail: httpDetail, hasHTTPDetail: hasHTTPDetail, services: assetServices,
			actions: assetActions, businessImpact: businessImpactByEntry, options: options,
		}
		candidates = append(candidates, buildAssetPriorityCandidate(assetInput, activeCfg))
		var shadowAsset *priorityEntryCandidate
		if shadowCfg != nil {
			value := buildAssetPriorityCandidate(assetInput, *shadowCfg)
			shadowAsset = &value
		}
		shadowCandidates = append(shadowCandidates, shadowAsset)
		if hasHTTPDetail {
			candidates = append(candidates, buildHTTPPriorityCandidate(assetInput, activeCfg))
			var shadowHTTP *priorityEntryCandidate
			if shadowCfg != nil {
				value := buildHTTPPriorityCandidate(assetInput, *shadowCfg)
				shadowHTTP = &value
			}
			shadowCandidates = append(shadowCandidates, shadowHTTP)
		}
		for _, service := range assetServices {
			if strings.TrimSpace(service.IP) == "" && strings.TrimSpace(asset.IP) == "" && strings.TrimSpace(asset.Domain) == "" {
				continue
			}
			candidates = append(candidates, buildServicePriorityCandidate(assetInput, service, activeCfg))
			var shadowService *priorityEntryCandidate
			if shadowCfg != nil {
				value := buildServicePriorityCandidate(assetInput, service, *shadowCfg)
				shadowService = &value
			}
			shadowCandidates = append(shadowCandidates, shadowService)
		}
	}
	feedbackByScore := make(map[int64]db.AssetPriorityFeedback)
	for i := range candidates {
		candidate := &candidates[i]
		if options.taskScoped {
			candidate.TaskFit = "in_scope"
			if candidate.BlockReason != "" {
				candidate.EligibilityStatus = "blocked"
			} else {
				candidate.EligibilityStatus = "eligible"
			}
			switch {
			case candidate.NeedsFindingReview:
				candidate.CoverageState = "finding_review"
			case candidate.NeedsRefresh:
				candidate.CoverageState = "refresh_candidate"
			case candidate.NeedsRotation:
				candidate.CoverageState = "rotation_candidate"
			default:
				candidate.CoverageState = "uncovered_candidate"
			}
		} else {
			candidate.CoverageState = "inventory"
		}
		profileCompleteness := float64(candidate.ProfileCompleteness)
		missingData := append([]string{}, candidate.MissingProfile...)
		if !priorityComponentApplicable(candidate.ScoreComponents, "impact") {
			missingData = append(missingData, "business_impact")
		}
		if len(candidate.MissingProfile) > 0 {
			missingData = append(missingData, "profile_fields")
		}
		if candidate.ScoreBasis == "unobserved" {
			missingData = append(missingData, "entry_locator")
		}
		triggerReason := strings.TrimSpace(options.triggerReason)
		if triggerReason == "" {
			if options.taskScoped {
				triggerReason = "planner_recompute"
			} else {
				triggerReason = "evidence_recompute"
			}
		}
		scoreID, err := assetStore.UpsertAssetEntryScore(db.AssetEntryScoreInput{
			AssetID: candidate.AssetID, EntryKind: candidate.EntryKind, EntryKey: candidate.EntryKey,
			PriorityScore: candidate.PriorityScore, PriorityBand: candidate.PriorityBand,
			Confidence: candidate.Confidence, ProfileCompleteness: &profileCompleteness,
			ProfileStatus: candidate.ProfileStatus, ScoreStatus: candidate.ScoreStatus, ScoreBasis: candidate.ScoreBasis,
			Components: candidate.ScoreComponents,
			Reasons: []map[string]any{{
				"selection_reason":        candidate.SelectionReason,
				"finding_evidence":        candidate.EvidenceFindings,
				"scan_candidate_evidence": candidate.EvidenceCandidates,
				"risk_intel_evidence":     candidate.EvidenceRiskSignals,
			}},
			MissingData: missingData, ModelVersion: activeCfg.ModelVersion,
			ProfileModelVersion: assetPriorityProfileModelVersion, EvidenceUpdatedAt: candidate.EvidenceObservedAt,
			TriggerReason: triggerReason,
		})
		if err != nil {
			return nil, fmt.Errorf("store priority score: %w", err)
		}
		candidate.ScoreID = &scoreID
		if shadowCfg != nil && i < len(shadowCandidates) && shadowCandidates[i] != nil {
			shadow := shadowCandidates[i]
			activeBand := candidate.PriorityBand
			if activeBand == "" {
				activeBand = "insufficient_data"
			}
			activeBasis := candidate.ScoreBasis
			if activeBasis == "" {
				activeBasis = "unobserved"
			}
			shadowBand := shadow.PriorityBand
			if shadowBand == "" {
				shadowBand = "insufficient_data"
			}
			shadowBasis := shadow.ScoreBasis
			if shadowBasis == "" {
				shadowBasis = "unobserved"
			}
			if err := assetStore.UpsertAssetEntryShadowScore(db.AssetEntryShadowScoreInput{
				ScoreID: scoreID, AssetID: candidate.AssetID,
				EntryKind: candidate.EntryKind, EntryKey: candidate.EntryKey,
				ActiveModelVersion: activeCfg.ModelVersion, ShadowModelVersion: shadowCfg.ModelVersion,
				ActiveScore: candidate.PriorityScore, ActiveBand: activeBand, ActiveBasis: activeBasis,
				ShadowScore: shadow.PriorityScore, ShadowBand: shadowBand, ShadowBasis: shadowBasis,
				ShadowComponents: shadow.ScoreComponents, ShadowMissing: shadow.MissingProfile,
			}); err != nil {
				return nil, fmt.Errorf("store shadow priority score: %w", err)
			}
		}
	}
	scoreIDs := make([]int64, 0, len(candidates))
	for i := range candidates {
		if candidates[i].ScoreID != nil {
			scoreIDs = append(scoreIDs, *candidates[i].ScoreID)
		}
	}
	if len(scoreIDs) > 0 {
		loadedFeedback, err := assetStore.ActiveAssetPriorityFeedback(scoreIDs)
		if err != nil {
			return nil, fmt.Errorf("load active ranking feedback: %w", err)
		}
		feedbackByScore = loadedFeedback
	}
	for i := range candidates {
		candidate := &candidates[i]
		if candidate.ScoreID != nil {
			if feedback, ok := feedbackByScore[*candidate.ScoreID]; ok {
				value := feedback
				candidate.Feedback = &value
			}
		}
		candidate.EffectiveScore = priorityEffectiveScoreWithConfig(candidate.PriorityScore, candidate.ScoreBasis, candidate.Feedback, activeCfg)
		candidate.EffectiveBand = priorityBand(candidate.EffectiveScore, activeCfg)
		if candidate.EffectiveBand == "" {
			candidate.EffectiveBand = "insufficient_data"
		}
		if options.taskScoped {
			candidate.RecommendedActions = priorityRecommendedActions(candidate)
			if len(candidate.RecommendedActions) > 0 {
				candidate.NextAction, _ = candidate.RecommendedActions[0]["action_id"].(string)
			}
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if options.taskScoped {
			coverageRank := func(candidate priorityEntryCandidate) int {
				switch candidate.CoverageState {
				case "finding_review":
					return 0
				case "uncovered_candidate":
					return 1
				case "refresh_candidate":
					return 2
				case "rotation_candidate":
					return 3
				default:
					return 4
				}
			}
			if coverageRank(candidates[i]) != coverageRank(candidates[j]) {
				return coverageRank(candidates[i]) < coverageRank(candidates[j])
			}
		}
		if candidates[i].EligibilityStatus != candidates[j].EligibilityStatus {
			return candidates[i].EligibilityStatus != "blocked"
		}
		if candidates[i].EffectiveScore != nil && candidates[j].EffectiveScore != nil && *candidates[i].EffectiveScore != *candidates[j].EffectiveScore {
			return *candidates[i].EffectiveScore > *candidates[j].EffectiveScore
		}
		if (candidates[i].EffectiveScore != nil) != (candidates[j].EffectiveScore != nil) {
			return candidates[i].EffectiveScore != nil
		}
		if candidates[i].ScoreBasis != candidates[j].ScoreBasis {
			return candidates[i].ScoreBasis == "risk_backed"
		}
		if candidates[i].ProfileCompleteness != candidates[j].ProfileCompleteness {
			return candidates[i].ProfileCompleteness < candidates[j].ProfileCompleteness
		}
		if candidates[i].Label != candidates[j].Label {
			return candidates[i].Label < candidates[j].Label
		}
		if candidates[i].AssetID != candidates[j].AssetID {
			return candidates[i].AssetID < candidates[j].AssetID
		}
		if candidates[i].EntryKind != candidates[j].EntryKind {
			return candidates[i].EntryKind < candidates[j].EntryKind
		}
		return candidates[i].EntryKey < candidates[j].EntryKey
	})
	return candidates, nil
}

// listPriorityEntries provides a deterministic first-pass Planner queue from
// assets that the current task has not covered. Scope membership is resolved
// by the existing task-scope query before any asset details are loaded.
func (t *ToolSet) listPriorityEntries() actool.CoreTool {
	return readTool(
		"list_priority_entries",
		"Return a small, deterministic queue of uncovered assets and server-verified finding review targets in this task's operator-approved test scope. Recalculates and stores a derived score snapshot; it does not initiate network activity. Reports priority_band=insufficient_data when evidence coverage is insufficient. Execution tools still recheck scope.",
		obj(map[string]any{"limit": intp("Maximum candidates, default 10, max 20.")}),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			if t.as == nil {
				return actool.Errorf("list_priority_entries is not enabled: AssetStore is not initialized"), nil
			}
			if t.taskID <= 0 {
				return actool.Errorf("list_priority_entries requires the current task context"), nil
			}
			var args struct {
				Limit int `json:"limit"`
			}
			_ = json.Unmarshal(in, &args)
			limit := clampToolLimit(args.Limit, 10)
			if limit > 20 {
				limit = 20
			}

			// Walk the entire task-scoped candidate set before ranking. Taking a
			// fixed multiplier here can silently omit the true Top-N when a later
			// page contains stronger evidence.
			const pageSize = 200
			backlog := make([]db.CoverageAsset, 0)
			total := 0
			for offset := 0; ; offset += pageSize {
				page, count, err := t.as.ListAssetPriorityCandidates(t.taskID, pageSize, offset)
				if err != nil {
					return actool.Errorf("load task-scope candidates: " + err.Error()), nil
				}
				total = count
				backlog = append(backlog, page...)
				if len(page) == 0 || len(backlog) >= total {
					break
				}
			}
			ids := make([]int64, 0, len(backlog))
			labels := make(map[int64]string, len(backlog))
			refreshByAsset := make(map[int64]bool, len(backlog))
			rotationByAsset := make(map[int64]bool, len(backlog))
			for _, item := range backlog {
				ids = append(ids, item.ID)
				labels[item.ID] = item.Label
				refreshByAsset[item.ID] = item.NeedsRefresh
				rotationByAsset[item.ID] = item.NeedsRotation
			}
			var assets []*db.Asset
			if len(ids) > 0 {
				scopedAssets, err := t.as.GetByIDsInScope(t.taskID, ids)
				if err != nil {
					return actool.Errorf("load scoped asset details: " + err.Error()), nil
				}
				assets = scopedAssets
			}
			opts := priorityEvaluationOptions{
				taskScoped:      true,
				refreshByAsset:  refreshByAsset,
				rotationByAsset: rotationByAsset,
			}
			if t.ts != nil && t.taskTrafficChecker != nil && t.taskID > 0 {
				opts.findingProof = func(ctx context.Context, findingID int64) (bool, error) {
					check, err := t.ts.VerifyFindingProofForFinding(ctx, t.taskID, findingID, t.taskTrafficChecker)
					if err != nil {
						return false, err
					}
					return check != nil && check.Proven, nil
				}
			}
			candidates, err := evaluatePriorityAssets(ctx, t.as, assets, labels, opts)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			activeCfg, _, _ := loadPriorityModelConfigs(t.as)
			evaluatedEntryCount := len(candidates)
			candidates = applyPriorityDiversity(candidates, activeCfg)
			eligible, blocked := splitPriorityCandidates(candidates)
			if len(eligible) > limit {
				eligible = eligible[:limit]
			}
			if len(blocked) > 5 {
				blocked = blocked[:5]
			}
			return jsonResult(map[string]any{
				"model_version":              activeCfg.ModelVersion,
				"candidates":                 eligible,
				"blocked_candidates":         blocked,
				"candidate_count_in_backlog": total,
				"evaluated_asset_count":      len(backlog),
				"evaluated_entry_count":      evaluatedEntryCount,
				"returned_count":             len(eligible),
				"truncated":                  evaluatedEntryCount > len(eligible),
				"evaluation_truncated":       false,
				"ordering":                   "coverage state first, then effective score (feedback-adjusted), risk_backed ahead of inspection_only on ties, then profile gaps; at most two entries per asset are promoted before the remaining candidates",
				"limitations":                []string{"Business impact remains unknown until an operator labels the entry. Inspection-only scores are scaled into the active model configuration's inspection ceiling (59/100 by default) and are not evidence of vulnerability.", "Scores use a fixed denominator: an applicable component contributes weight x normalized value and a missing component contributes zero, so new evidence never renormalises a score downwards. Legacy asset profile fields lack per-field observation times; structured HTTP/service observations, risk intelligence and scan candidates use the freshness windows in the active model configuration. The action log, cooldown inputs and shadow comparator are active; automatic weight tuning is not enabled."},
			})
		},
	)
}

// getPriorityExplanation retrieves a persisted explanation only if the score's
// asset still belongs to the current task's approved scope.
func (t *ToolSet) getPriorityExplanation() actool.CoreTool {
	return readTool(
		"get_priority_explanation",
		"Return the stored score components, evidence references, profile gaps, and model timestamps for a score from list_priority_entries. The current task's approved scope is rechecked; this tool does not initiate network activity.",
		obj(map[string]any{"score_id": intp("Score ID returned by list_priority_entries.")}),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			if t.as == nil || t.taskID <= 0 {
				return actool.Errorf("get_priority_explanation requires an initialized asset store and current task context"), nil
			}
			var args struct {
				ScoreID int64 `json:"score_id"`
			}
			if err := json.Unmarshal(in, &args); err != nil || args.ScoreID <= 0 {
				return actool.Errorf("score_id must be a positive integer"), nil
			}
			explanation, err := t.as.GetAssetPriorityExplanation(t.taskID, args.ScoreID)
			if err != nil {
				return actool.Errorf("load priority explanation: " + err.Error()), nil
			}
			if explanation == nil {
				return actool.Errorf("priority score not found in the current task scope"), nil
			}
			return jsonResult(explanation)
		},
	)
}

// recordPriorityDecision preserves the Planner's choice against the current
// score snapshot. It records audit data only and never starts an action.
func (t *ToolSet) recordPriorityDecision() actool.CoreTool {
	return writeTool(
		"record_priority_decision",
		"Append an audit record for a task-scoped priority candidate decision. Record selected for the chosen candidate, skipped for a candidate deliberately deferred, or outside_queue for a justified target not returned by list_priority_entries. This records the score snapshot and rationale only; it does not authorize or execute work.",
		obj(map[string]any{
			"score_id":  intp("Score ID from list_priority_entries or get_priority_explanation."),
			"decision":  str("selected | skipped | outside_queue"),
			"reason":    str("Concrete goal, evidence, coverage, or budget reason (1–2000 characters)."),
			"action_id": str("Optional recommended action identifier."),
		}),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			if t.as == nil || t.taskID <= 0 {
				return actool.Errorf("record_priority_decision requires an initialized asset store and current task context"), nil
			}
			var args struct {
				ScoreID  int64  `json:"score_id"`
				Decision string `json:"decision"`
				Reason   string `json:"reason"`
				ActionID string `json:"action_id"`
			}
			if err := json.Unmarshal(in, &args); err != nil {
				return actool.Errorf("invalid decision input: " + err.Error()), nil
			}
			if err := t.as.RecordAssetPriorityDecision(t.taskID, args.ScoreID, args.Decision, args.Reason, args.ActionID); err != nil {
				return actool.Errorf("record priority decision: " + err.Error()), nil
			}
			return jsonResult(map[string]any{"recorded": true, "score_id": args.ScoreID, "decision": strings.TrimSpace(strings.ToLower(args.Decision))})
		},
	)
}

func scorePriorityEntryLegacy(
	asset *db.Asset,
	label string,
	findings []db.AssetPriorityFinding,
	scanCandidates []db.AssetPriorityScanCandidate,
	riskSignals []db.AssetPriorityRiskSignal,
	observedProducts []priorityObservedProduct,
) priorityEntryCandidate {
	if strings.Contains(label, "://") {
		if safeLabel := normalizePriorityURL(label); safeLabel != "" {
			label = safeLabel
		}
	}
	fields, weights := assetProfileFields(asset)
	total, present := 0, 0
	missing := make([]string, 0)
	for field, weight := range weights {
		total += weight
		if fields[field] {
			present += weight
		} else {
			missing = append(missing, field)
		}
	}
	sort.Strings(missing)
	completeness := 0
	if total > 0 {
		completeness = present * 100 / total
	}
	kind, key := "asset", "self"
	if asset.URL != "" || asset.ServiceType == "http" || asset.Type == "endpoint" {
		kind = "web_endpoint"
		key = normalizePriorityURL(asset.URL)
		if key == "" {
			key = strings.TrimSpace(asset.Domain)
		}
	}
	if label == "" {
		label = normalizePriorityURL(asset.URL)
	}
	if label == "" {
		label = asset.Domain
	}
	if label == "" {
		label = asset.IP
	}
	weaknessRating := 0
	weaknessKnown := len(findings) > 0 || len(scanCandidates) > 0
	needsReview := false
	findingIDs := make([]int64, 0, len(findings))
	for _, finding := range findings {
		findingIDs = append(findingIDs, finding.FindingID)
		// Only the server-side claim-level proof makes a finding count as
		// verified here. The triage status, persisted verification_status and
		// self-reported poe_level are display fields, not a proof verdict.
		verified := finding.ProofVerified
		rating := severityRating(finding.Severity)
		if !verified && rating > 3 {
			rating = 3
		}
		if rating > weaknessRating {
			weaknessRating = rating
		}
		if verified && finding.Status != "resolved" && finding.Status != "fixed" {
			needsReview = true
		}
	}
	scanCandidateIDs := make([]int64, 0, len(scanCandidates))
	for _, candidate := range scanCandidates {
		scanCandidateIDs = append(scanCandidateIDs, candidate.CandidateID)
		rating := severityRating(candidate.Severity)
		if candidate.State != "confirmed" && rating > 3 {
			rating = 3
		} else if rating > 4 {
			rating = 4
		}
		if rating > weaknessRating {
			weaknessRating = rating
		}
	}
	evidenceCandidates := make([]map[string]any, 0, len(scanCandidates))
	for _, candidate := range scanCandidates {
		evidenceCandidates = append(evidenceCandidates, map[string]any{
			"candidate_id": candidate.CandidateID,
			"severity":     candidate.Severity,
			"state":        candidate.State,
			"category":     candidate.Category,
			"created_at":   candidate.CreatedAt,
		})
	}
	riskEvidence := make([]map[string]any, 0)
	for _, signal := range riskSignals {
		if !priorityEvidenceIsCurrent(signal.UpdatedAt) {
			continue
		}
		match, ok := evaluatePriorityRiskSignal(signal, observedProducts)
		if !ok {
			continue
		}
		weaknessKnown = true
		if match.Rating > weaknessRating {
			weaknessRating = match.Rating
		}
		riskEvidence = append(riskEvidence, priorityRiskEvidence(signal, match))
	}
	evidenceFindings := make([]map[string]any, 0, len(findings))
	for _, finding := range findings {
		evidence := map[string]any{
			"finding_id":          finding.FindingID,
			"severity":            finding.Severity,
			"status":              finding.Status,
			"verification_status": finding.VerificationStatus,
			"poe_level":           finding.POELevel,
			"server_verified":     finding.ProofVerified,
		}
		if finding.InheritedFromAsset {
			evidence["inherited_from"] = "asset"
		}
		evidenceFindings = append(evidenceFindings, evidence)
	}
	var weaknessRatingValue any
	if weaknessKnown {
		weaknessRatingValue = weaknessRating
	}
	var exposureRatingValue any
	if asset.StatusCode != nil {
		exposureRatingValue = 2
	}
	weaknessComponent := map[string]any{
		"weight": 50, "rating": weaknessRatingValue, "applicable": weaknessKnown,
		"evidence_finding_ids": findingIDs, "evidence_scan_candidate_ids": scanCandidateIDs,
	}
	if len(riskEvidence) > 0 {
		weaknessComponent["evidence_risk_cves"] = riskEvidence
	}
	components := map[string]any{
		"weakness": weaknessComponent,
		"exposure": map[string]any{"weight": 30, "rating": exposureRatingValue, "applicable": asset.StatusCode != nil, "reason": "recentness is not yet evaluated"},
		"impact":   map[string]any{"weight": 20, "rating": nil, "applicable": false, "reason": "business criticality evidence is not joined"},
	}
	candidate := priorityEntryCandidate{
		AssetID: asset.ID, EntryKind: kind, EntryKey: key, Label: label,
		Confidence:          nil,
		ConfidenceNote:      "Confidence is withheld until evidence freshness and source independence are evaluated.",
		ScoreStatus:         "current",
		ProfileCompleteness: completeness, ProfileStatus: "incomplete", MissingProfile: missing, ScoreComponents: components,
		EvidenceFindings:   evidenceFindings,
		EvidenceFindingIDs: findingIDs, EvidenceCandidateIDs: scanCandidateIDs,
		EvidenceCandidates:  evidenceCandidates,
		EvidenceRiskSignals: riskEvidence,
		NeedsFindingReview:  needsReview,
	}
	recalculatePriorityCandidate(&candidate)
	reason := "Technical profile has missing fields; gather low-impact fingerprints before targeted validation."
	if needsReview {
		reason = "An active server-verified finding is linked to this asset; review its evidence before repeating discovery scans."
	} else if candidate.PriorityScore != nil && len(riskEvidence) > 0 {
		reason = "Current exposure and concrete matched threat intelligence support a preliminary priority score. External CVE intelligence is not proof of exploitability."
	} else if candidate.PriorityScore != nil {
		reason = "Current weakness evidence and exposure support a preliminary priority score."
	}
	if len(missing) == 0 {
		if !needsReview && candidate.PriorityScore == nil {
			reason = "Profile fields are populated, but risk evidence coverage is insufficient for a numeric priority score."
		}
	}
	candidate.SelectionReason = reason
	return candidate
}

const priorityEvidenceFreshnessWindow = 30 * 24 * time.Hour

func scorePriorityHTTPEntryLegacy(asset *db.Asset, observation db.AssetHTTPDetail, scanCandidates []db.AssetPriorityScanCandidate, cfgs ...AssetPriorityModelConfig) priorityEntryCandidate {
	cfg := resolvePriorityModelConfig(cfgs)
	if cfg.Algorithm != assetPriorityAlgorithmLegacyV2 {
		cfg = LegacyAssetPriorityV2ModelConfig()
	}
	observed := *asset
	observed.URL = observation.URL
	if observed.URL == "" {
		observed.URL = observation.FinalURL
	}
	observed.ServiceType = "http"
	observed.StatusCode = observation.StatusCode
	observed.WebServer = observation.Server
	observed.TLS, _ = json.Marshal(observation.TLS)
	label := normalizePriorityURL(observed.URL)
	if label == "" {
		label = asset.Domain
	}
	if !priorityEvidenceIsCurrent(observation.ObservedAt, cfg) {
		observed.StatusCode = nil
	}
	currentScan := matchingHTTPScanCandidates(observation, scanCandidates, cfg)
	candidate := scorePriorityEntry(&observed, label, nil, currentScan, nil, nil, cfg)
	candidate.ProfileCompleteness, candidate.MissingProfile = priorityProfileCompleteness(map[string]bool{
		"host_or_url": label != "", "http_status": observation.StatusCode != nil,
		"page_title": false, "web_technology": false, "service_product": false,
		"service_version": false, "tls_fingerprint": len(observation.TLS) > 0,
		"web_server": observation.Server != "",
	}, map[string]int{
		"host_or_url": 10, "http_status": 15, "page_title": 10,
		"web_technology": 20, "service_product": 15, "service_version": 15,
		"tls_fingerprint": 10, "web_server": 5,
	})
	candidate.EntryKind = "web_endpoint"
	if candidate.EntryKey == "" || candidate.EntryKey == "self" {
		candidate.EntryKey = label
	}
	candidate.Label = label
	candidate.EvidenceObservedAt = &observation.ObservedAt
	httpCurrent := priorityEvidenceIsCurrent(observation.ObservedAt, cfg)
	if !httpCurrent {
		candidate.ProfileStatus = "stale"
		candidate.MissingProfile = append(candidate.MissingProfile, "http_observation_stale")
	} else if observation.StatusCode == nil {
		candidate.MissingProfile = append(candidate.MissingProfile, "http_status")
	}
	setPriorityExposure(candidate.ScoreComponents, 2, observation.StatusCode != nil && httpCurrent,
		"direct HTTP observation; freshness window 30 days", observation.ObservedAt)
	if httpCurrent && candidate.ProfileCompleteness == 100 {
		candidate.ProfileStatus = "current"
	} else if httpCurrent {
		candidate.ProfileStatus = "incomplete"
	}
	recalculatePriorityCandidate(&candidate, cfg)
	if len(currentScan) == 0 {
		candidate.ScoreComponents["weakness"] = map[string]any{"weight": cfg.weight("risk_backed", "weakness"), "rating": nil, "applicable": false, "reason": "no current weakness evidence is precisely linked to this endpoint"}
		recalculatePriorityCandidate(&candidate, cfg)
		if candidate.PriorityScore != nil {
			candidate.ScoreBasis = "inspection_only"
		}
		candidate.SelectionReason = "A web endpoint has a direct HTTP observation; no current weakness candidate is precisely linked to its URL."
	} else if candidate.PriorityScore != nil {
		candidate.SelectionReason = "A current direct HTTP observation and URL-matched scanner candidate support this preliminary priority score."
	} else {
		candidate.SelectionReason = "The endpoint lacks a current exposure or weakness combination required by the legacy scoring gate."
	}
	setPriorityEvidenceConfidence(&candidate, observation.StatusCode != nil && httpCurrent)
	return candidate
}

func scorePriorityServiceEntryLegacy(asset *db.Asset, service db.AssetServiceDetail, scanCandidates []db.AssetPriorityScanCandidate, riskSignals []db.AssetPriorityRiskSignal, cfgs ...AssetPriorityModelConfig) priorityEntryCandidate {
	cfg := resolvePriorityModelConfig(cfgs)
	if cfg.Algorithm != assetPriorityAlgorithmLegacyV2 {
		cfg = LegacyAssetPriorityV2ModelConfig()
	}
	observed := *asset
	observed.Type = "ip"
	observed.URL = ""
	observed.ServiceType = ""
	host := service.IP
	if host == "" {
		host = asset.IP
	}
	if host == "" {
		host = asset.Domain
	}
	observed.IP = host
	port := service.Port
	observed.Port = &port
	observed.OpenPorts = nil
	observed.ServiceName = service.ServiceName
	observed.ServiceProduct = service.Product
	observed.ServiceVersion = service.Version
	observed.ServiceCPE = service.CPE
	observed.StatusCode = nil
	label := net.JoinHostPort(host, strconv.Itoa(service.Port)) + "/" + strings.ToLower(strings.TrimSpace(service.Protocol))
	currentScan := matchingServiceScanCandidates(service, asset, scanCandidates, cfg)
	serviceProducts := observedServicePriorityProducts(service)
	currentRisk := matchingServiceRiskSignals(service, riskSignals, cfg)
	candidate := scorePriorityEntry(&observed, label, nil, currentScan, currentRisk, serviceProducts, cfg)
	candidate.ProfileCompleteness, candidate.MissingProfile = priorityProfileCompleteness(map[string]bool{
		"host_or_ip": host != "", "open_ports": service.Port > 0,
		"service_product": service.Product != "" || service.ServiceName != "",
		"service_version": service.Version != "", "service_cpe": len(service.CPE) > 0,
	}, map[string]int{
		"host_or_ip": 15, "open_ports": 20, "service_product": 20,
		"service_version": 25, "service_cpe": 20,
	})
	candidate.EntryKind = "network_service"
	candidate.EntryKey = label
	candidate.Label = label
	candidate.EvidenceObservedAt = &service.LastSeen
	serviceCurrent := priorityEvidenceIsCurrent(service.LastSeen, cfg)
	open := strings.EqualFold(strings.TrimSpace(service.State), "open")
	rating := 0
	if open {
		rating = 3
	}
	setPriorityExposure(candidate.ScoreComponents, rating, serviceCurrent,
		"port-level service observation; freshness window 30 days", service.LastSeen)
	if serviceCurrent && candidate.ProfileCompleteness == 100 {
		candidate.ProfileStatus = "current"
	} else if serviceCurrent {
		candidate.ProfileStatus = "incomplete"
	}
	hasWeakness := priorityComponentApplicable(candidate.ScoreComponents, "weakness")
	recalculatePriorityCandidate(&candidate, cfg)
	if !serviceCurrent || !open {
		clearPriorityScore(&candidate)
	}
	switch {
	case !serviceCurrent:
		candidate.ProfileStatus = "stale"
		candidate.MissingProfile = append(candidate.MissingProfile, "service_observation_stale")
		candidate.SelectionReason = "The port-level observation is stale; refresh service data before targeted validation."
	case !open:
		candidate.SelectionReason = "The latest port-level observation does not report an open service."
	case hasWeakness:
		candidate.SelectionReason = "Current service exposure and entry-matched weakness or product/version threat intelligence support this preliminary priority score. External CVE intelligence is not proof of exploitability."
	default:
		candidate.SelectionReason = "A directly observed open network service is available; entry-specific weakness evidence is not linked yet."
	}
	setPriorityEvidenceConfidence(&candidate, serviceCurrent)
	return candidate
}

func setPriorityExposure(components map[string]any, rating int, applicable bool, reason string, observedAt time.Time) {
	var value any
	normalized := 0.0
	if applicable {
		value = rating
		normalized = clampPriorityRatio(float64(rating) / float64(assetPriorityExposureMaxRating))
	}
	components["exposure"] = map[string]any{
		"weight": 25, "rating": value, "normalized": normalized,
		"scale_max": assetPriorityExposureMaxRating, "applicable": applicable,
		"reason": reason, "observed_at": observedAt,
	}
}

// setPriorityEvidenceConfidence derives an independent 0-100 quality signal
// from the evidence already attached to one entry. It never changes
// priority_score, and only leaves confidence empty when the entry has no
// usable locator.
func setPriorityEvidenceConfidence(candidate *priorityEntryCandidate, directObservation bool) {
	if candidate == nil || !candidate.locatable {
		return
	}
	if candidate.ScoreComponents == nil {
		candidate.ScoreComponents = map[string]any{}
	}
	families := make([]string, 0, 5)
	addFamily := func(name string, present bool) {
		if present {
			families = append(families, name)
		}
	}
	addFamily("direct_observation", directObservation)
	addFamily("technical_profile", candidate.ProfileCompleteness >= 25)
	hasFinding := len(candidate.EvidenceFindings) > 0
	serverVerified := false
	for _, item := range candidate.EvidenceFindings {
		if verified, ok := item["server_verified"].(bool); ok && verified {
			serverVerified = true
			break
		}
	}
	addFamily("finding", hasFinding)
	hasCandidate := len(candidate.EvidenceCandidates) > 0
	confirmedCandidate := false
	for _, item := range candidate.EvidenceCandidates {
		if state, ok := item["state"].(string); ok && strings.EqualFold(strings.TrimSpace(state), "confirmed") {
			confirmedCandidate = true
			break
		}
	}
	addFamily("scan_candidate", hasCandidate)
	hasRisk := len(candidate.EvidenceRiskSignals) > 0
	addFamily("risk_intel", hasRisk)

	coverageRating := 1 + len(families)
	if coverageRating > 5 {
		coverageRating = 5
	}
	reliabilityRating := 1
	strongestSource := "locator_only"
	raise := func(value int, source string) {
		if value > reliabilityRating {
			reliabilityRating = value
			strongestSource = source
		}
	}
	if candidate.ProfileCompleteness >= 25 {
		raise(2, "asset_profile")
	}
	if hasRisk {
		raise(2, "risk_intelligence")
	}
	if hasCandidate {
		if confirmedCandidate {
			raise(4, "confirmed_scan_candidate")
		} else {
			raise(2, "scan_candidate")
		}
	}
	if directObservation {
		raise(3, "direct_observation")
	}
	if hasFinding {
		if serverVerified {
			raise(5, "server_verified_finding")
		} else {
			raise(3, "unverified_finding")
		}
	}
	independenceRating := len(families)
	if independenceRating < 1 {
		independenceRating = 1
	}
	// Full source provenance is not persisted yet. Distinct evidence families
	// are a conservative proxy and are capped below the top rating.
	if independenceRating > 4 {
		independenceRating = 4
	}
	freshnessRating := 1
	var observedAt any
	var ageHours any
	if candidate.EvidenceObservedAt != nil && !candidate.EvidenceObservedAt.IsZero() {
		ts := candidate.EvidenceObservedAt.UTC()
		observedAt = ts
		age := time.Since(ts)
		if age < 0 {
			age = 0
		}
		ageHours = roundPriorityValue(age.Hours(), 1)
		switch {
		case age <= 24*time.Hour:
			freshnessRating = 5
		case age <= 7*24*time.Hour:
			freshnessRating = 4
		case age <= 14*24*time.Hour:
			freshnessRating = 3
		case age <= priorityEvidenceFreshnessWindow:
			freshnessRating = 2
		}
	}
	value := roundPriorityValue(float64(35*coverageRating+25*reliabilityRating+20*independenceRating+20*freshnessRating)/5, 1)
	candidate.Confidence = &value
	candidate.ConfidenceNote = "Confidence rates evidence coverage, strongest source reliability, distinct evidence families and freshness for this entry. It is independent of the priority score."
	candidate.ScoreComponents["confidence"] = map[string]any{
		"value": value,
		"factors": map[string]any{
			"evidence_coverage":   map[string]any{"rating": coverageRating, "weight": 35, "families": append([]string(nil), families...)},
			"source_reliability":  map[string]any{"rating": reliabilityRating, "weight": 25, "source": strongestSource},
			"source_independence": map[string]any{"rating": independenceRating, "weight": 20, "distinct_families": len(families), "reason": "conservative proxy based on distinct evidence families; full source provenance is not available"},
			"freshness":           map[string]any{"rating": freshnessRating, "weight": 20, "observed_at": observedAt, "age_hours": ageHours},
		},
	}
}

func priorityEvidenceIsCurrent(observedAt time.Time, cfgs ...AssetPriorityModelConfig) bool {
	if observedAt.IsZero() {
		return false
	}
	age := time.Since(observedAt)
	cfg := resolvePriorityModelConfig(cfgs)
	return age >= -5*time.Minute && age <= cfg.freshnessWindow("risk_signal")
}

func priorityTimeWithin(observedAt time.Time, window time.Duration) bool {
	if observedAt.IsZero() {
		return false
	}
	age := time.Since(observedAt)
	return age >= -5*time.Minute && age <= window
}

func priorityHTTPObservationIsCurrent(observedAt time.Time, cfgs ...AssetPriorityModelConfig) bool {
	cfg := resolvePriorityModelConfig(cfgs)
	return priorityTimeWithin(observedAt, cfg.freshnessWindow("http"))
}

func priorityServiceObservationIsCurrent(observedAt time.Time, cfgs ...AssetPriorityModelConfig) bool {
	cfg := resolvePriorityModelConfig(cfgs)
	return priorityTimeWithin(observedAt, cfg.freshnessWindow("service"))
}

func priorityScanCandidateIsCurrent(observedAt time.Time, cfgs ...AssetPriorityModelConfig) bool {
	cfg := resolvePriorityModelConfig(cfgs)
	return priorityTimeWithin(observedAt, cfg.freshnessWindow("scan_candidate"))
}

func priorityRiskSignalIsCurrent(observedAt time.Time, cfgs ...AssetPriorityModelConfig) bool {
	cfg := resolvePriorityModelConfig(cfgs)
	return priorityTimeWithin(observedAt, cfg.freshnessWindow("risk_signal"))
}

func priorityProfileCompleteness(fields map[string]bool, weights map[string]int) (int, []string) {
	total, present := 0, 0
	missing := make([]string, 0)
	for field, weight := range weights {
		total += weight
		if fields[field] {
			present += weight
		} else {
			missing = append(missing, field)
		}
	}
	sort.Strings(missing)
	if total == 0 {
		return 0, missing
	}
	return present * 100 / total, missing
}

// scorePriorityEntry is the shared v3/v4 entry-level scorer. It always distinguishes
// risk-backed evidence from inspection-only value; a located entry receives a
// numeric score unless it cannot be addressed at all.
func scorePriorityEntry(
	asset *db.Asset,
	label string,
	findings []db.AssetPriorityFinding,
	scanCandidates []db.AssetPriorityScanCandidate,
	riskSignals []db.AssetPriorityRiskSignal,
	observedProducts []priorityObservedProduct,
	cfgs ...AssetPriorityModelConfig,
) priorityEntryCandidate {
	cfg := resolvePriorityModelConfig(cfgs)
	if strings.Contains(label, "://") {
		if safeLabel := normalizePriorityURL(label); safeLabel != "" {
			label = safeLabel
		}
	}
	fields, weights := assetProfileFields(asset)
	completeness, missing := priorityProfileCompleteness(fields, weights)
	kind, key := "asset", "self"
	if asset.URL != "" || asset.ServiceType == "http" || asset.Type == "endpoint" {
		kind = "web_endpoint"
		key = normalizePriorityURL(asset.URL)
		if key == "" {
			key = strings.TrimSpace(asset.Domain)
		}
	}
	if label == "" {
		label = normalizePriorityURL(asset.URL)
	}
	if label == "" {
		label = asset.Domain
	}
	if label == "" {
		label = asset.IP
	}
	if label == "" {
		label = asset.AppName
	}
	if label == "" {
		label = asset.RootDomain
	}
	locatable := priorityEntryLocatable(asset, label)
	weaknessRating := 0
	weaknessKnown := false
	needsReview := false
	v4 := cfg.Algorithm == assetPriorityAlgorithmBoundedV4
	weaknessItems := make([]priorityWeaknessItem, 0, len(findings)+len(scanCandidates)+len(riskSignals))
	findingIDs := make([]int64, 0, len(findings))
	evidenceFindings := make([]map[string]any, 0, len(findings))
	for _, finding := range findings {
		if priorityFindingClosed(finding.Status) {
			continue
		}
		findingIDs = append(findingIDs, finding.FindingID)
		verified := finding.ProofVerified
		rating := severityRating(finding.Severity)
		if !verified && rating > 3 {
			rating = 3
		}
		weaknessKnown = true
		if rating > weaknessRating {
			weaknessRating = rating
		}
		if verified {
			needsReview = true
		}
		if v4 {
			value := severityValue(finding.Severity)
			verification := "unverified"
			if verified {
				verification = "server_verified"
			} else {
				// Unverified findings stay meaningful but keep their internal
				// order: the 0.85 multiplier keeps them below every verified
				// finding of the same or higher severity without collapsing
				// critical, high, medium and low into one value.
				value *= 0.85
			}
			detail := map[string]any{
				"finding_id": finding.FindingID, "severity": finding.Severity, "verification": verification,
			}
			if inherited := finding.InheritedFromAsset; inherited {
				detail["inherited_from"] = "asset"
			}
			weaknessItems = append(weaknessItems, priorityWeaknessItem{
				Key: fmt.Sprintf("finding:%d", finding.FindingID), Source: "finding", Value: value, Detail: detail,
			})
		}
		evidenceFindings = append(evidenceFindings, map[string]any{
			"finding_id":          finding.FindingID,
			"severity":            finding.Severity,
			"status":              finding.Status,
			"verification_status": finding.VerificationStatus,
			"poe_level":           finding.POELevel,
			"server_verified":     finding.ProofVerified,
		})
	}
	scanCandidateIDs := make([]int64, 0, len(scanCandidates))
	evidenceCandidates := make([]map[string]any, 0, len(scanCandidates))
	for _, candidate := range scanCandidates {
		if !priorityScanCandidateIsCurrent(candidate.CreatedAt, cfg) {
			continue
		}
		scanCandidateIDs = append(scanCandidateIDs, candidate.CandidateID)
		rating := severityRating(candidate.Severity)
		if candidate.State != "confirmed" && rating > 3 {
			rating = 3
		} else if rating > 4 {
			rating = 4
		}
		weaknessKnown = true
		if rating > weaknessRating {
			weaknessRating = rating
		}
		if v4 {
			value := severityValue(candidate.Severity)
			state := strings.ToLower(strings.TrimSpace(candidate.State))
			switch state {
			case "confirmed":
				value *= 0.8
			default:
				value *= 0.55
			}
			weaknessItems = append(weaknessItems, priorityWeaknessItem{
				Key: fmt.Sprintf("candidate:%d", candidate.CandidateID), Source: "scan_candidate", Value: value,
				Detail: map[string]any{
					"candidate_id": candidate.CandidateID, "severity": candidate.Severity,
					"state": candidate.State, "category": candidate.Category,
				},
			})
		}
		evidenceCandidates = append(evidenceCandidates, map[string]any{
			"candidate_id": candidate.CandidateID,
			"severity":     candidate.Severity,
			"state":        candidate.State,
			"category":     candidate.Category,
			"created_at":   candidate.CreatedAt,
		})
	}
	riskEvidence := make([]map[string]any, 0)
	for _, signal := range riskSignals {
		if !priorityRiskSignalIsCurrent(signal.UpdatedAt, cfg) {
			continue
		}
		match, ok := evaluatePriorityRiskSignal(signal, observedProducts)
		if !ok {
			continue
		}
		inherited := strings.HasPrefix(match.ObservedSource, "inherited_")
		if inherited {
			match.ObservedSource = strings.TrimPrefix(match.ObservedSource, "inherited_")
			if match.Rating > 1 {
				match.Rating--
			}
		}
		weaknessKnown = true
		if match.Rating > weaknessRating {
			weaknessRating = match.Rating
		}
		evidence := priorityRiskEvidence(signal, match)
		if inherited {
			evidence["inherited_from"] = "asset"
		}
		riskEvidence = append(riskEvidence, evidence)
		if v4 {
			detail := map[string]any{
				"cve_id": signal.CVEID, "severity": signal.Severity,
				"match_type": match.MatchType, "risk_rating": match.Rating,
			}
			if inherited {
				detail["inherited_from"] = "asset"
			}
			weaknessItems = append(weaknessItems, priorityWeaknessItem{
				Key: "risk:" + signal.CVEID, Source: "risk_intel",
				Value: priorityRiskRatingValue(match.Rating), Detail: detail,
			})
		}
	}
	var weaknessRatingValue any
	if weaknessKnown {
		weaknessRatingValue = weaknessRating
	}
	var exposureRatingValue any
	exposureApplicable := asset.StatusCode != nil
	if exposureApplicable {
		exposureRatingValue = 2
	}
	weaknessComponent := map[string]any{
		"weight": cfg.weight("risk_backed", "weakness"), "rating": weaknessRatingValue, "applicable": weaknessKnown,
		"evidence_finding_ids": findingIDs, "evidence_scan_candidate_ids": scanCandidateIDs,
	}
	if v4 {
		weaknessItems = dedupePriorityWeaknessItems(weaknessItems)
		value, bonus, breakdown := priorityWeaknessFromEvidence(weaknessItems)
		if weaknessKnown {
			weaknessComponent["rating"] = roundPriorityValue(1+4*value, 2)
		} else {
			weaknessComponent["rating"] = nil
		}
		weaknessComponent["normalized"] = roundPriorityValue(value, 4)
		weaknessComponent["corroboration_bonus"] = roundPriorityValue(bonus, 4)
		weaknessComponent["evidence_count"] = len(weaknessItems)
		weaknessComponent["breakdown"] = breakdown
		weaknessComponent["reason"] = "strongest current weakness evidence plus a bounded corroboration bonus from additional independent items"
	}
	if len(riskEvidence) > 0 {
		weaknessComponent["evidence_risk_cves"] = riskEvidence
	}
	components := map[string]any{
		"weakness": weaknessComponent,
		"exposure": map[string]any{
			"weight": cfg.weight("risk_backed", "exposure"), "rating": exposureRatingValue, "applicable": exposureApplicable,
			"reason": "recentness is evaluated from structured observations",
		},
		"impact": map[string]any{
			"weight": cfg.weight("risk_backed", "impact"), "rating": nil, "applicable": false,
			"normalized": 0, "reason": "operator business-impact label is absent",
		},
		"inspection_value": map[string]any{
			"weight": cfg.inspectionWeight(), "rating": 1, "normalized": 0,
			"applicable": locatable && cfg.Algorithm != assetPriorityAlgorithmLegacyV2,
			"reason":     "minimum inspection value for a located entry",
			"breakdown":  []map[string]any{},
		},
	}
	candidate := priorityEntryCandidate{
		AssetID: asset.ID, EntryKind: kind, EntryKey: key, Label: label,
		PriorityBand: "insufficient_data", EffectiveBand: "insufficient_data",
		Confidence:          nil,
		ConfidenceNote:      "Confidence is withheld until evidence freshness and source independence are evaluated.",
		ScoreStatus:         "current",
		ProfileCompleteness: completeness, ProfileStatus: "incomplete", MissingProfile: missing,
		ScoreComponents:  components,
		EvidenceFindings: evidenceFindings, EvidenceFindingIDs: findingIDs,
		EvidenceCandidateIDs: scanCandidateIDs, EvidenceCandidates: evidenceCandidates,
		EvidenceRiskSignals: riskEvidence, NeedsFindingReview: needsReview,
		locatable: locatable,
	}
	recalculatePriorityCandidate(&candidate, cfg)
	hasCurrentScan := false
	for _, scan := range scanCandidates {
		if priorityScanCandidateIsCurrent(scan.CreatedAt, cfg) {
			hasCurrentScan = true
			break
		}
	}
	applyPriorityInspectionValue(&candidate, asset.StatusCode != nil, hasCurrentScan, nil, cfg)
	candidate.SelectionReason = prioritySelectionReason(&candidate, locatable)
	return candidate
}

func scorePriorityHTTPEntry(
	asset *db.Asset,
	observation db.AssetHTTPDetail,
	scanCandidates []db.AssetPriorityScanCandidate,
	findings []db.AssetPriorityFinding,
	riskSignals []db.AssetPriorityRiskSignal,
	cfgs ...AssetPriorityModelConfig,
) priorityEntryCandidate {
	cfg := resolvePriorityModelConfig(cfgs)
	if cfg.Algorithm == assetPriorityAlgorithmLegacyV2 {
		return scorePriorityHTTPEntryLegacy(asset, observation, scanCandidates, cfg)
	}
	observed := *asset
	observed.URL = observation.URL
	if observed.URL == "" {
		observed.URL = observation.FinalURL
	}
	observed.ServiceType = "http"
	observed.StatusCode = observation.StatusCode
	if strings.TrimSpace(observation.Server) != "" {
		observed.WebServer = observation.Server
	}
	if len(observation.TLS) > 0 {
		observed.TLS, _ = json.Marshal(observation.TLS)
	}
	label := normalizePriorityURL(observed.URL)
	if label == "" {
		label = normalizePriorityURL(observation.FinalURL)
	}
	if label == "" {
		label = asset.Domain
	}
	if label == "" {
		label = asset.IP
	}
	httpCurrent := priorityHTTPObservationIsCurrent(observation.ObservedAt, cfg)
	if !httpCurrent {
		observed.StatusCode = nil
		observed.TLS = nil
	}
	observedProducts := markInheritedPriorityProducts(observedAssetPriorityProducts(asset))
	observedProducts = append(observedProducts, observedHTTPPriorityProducts(observation)...)
	candidate := scorePriorityEntry(&observed, label, findings, scanCandidates, riskSignals, observedProducts, cfg)
	httpFields := priorityHTTPProfileFields(asset, observation, cfg)
	candidate.ProfileCompleteness, candidate.MissingProfile = priorityProfileCompleteness(httpFields, priorityHTTPProfileWeights())
	candidate.EntryKind = "web_endpoint"
	if candidate.EntryKey == "" || candidate.EntryKey == "self" {
		candidate.EntryKey = label
	}
	candidate.Label = label
	candidate.EvidenceObservedAt = &observation.ObservedAt
	if !httpCurrent {
		candidate.ProfileStatus = "stale"
		candidate.MissingProfile = appendPriorityUnique(candidate.MissingProfile, "http_observation_stale")
	} else if observation.StatusCode == nil {
		candidate.MissingProfile = appendPriorityUnique(candidate.MissingProfile, "http_status")
	}
	setPriorityExposure(candidate.ScoreComponents, 2, observation.StatusCode != nil && httpCurrent,
		"direct HTTP observation; freshness window 7 days", observation.ObservedAt)
	candidate.ScoreComponents["profile_fields"] = priorityProfileFieldEvidence(asset, observation, cfg)
	if httpCurrent && candidate.ProfileCompleteness == 100 {
		candidate.ProfileStatus = "current"
	} else if httpCurrent {
		candidate.ProfileStatus = "incomplete"
	}
	applyPriorityInspectionValue(&candidate, httpCurrent && observation.StatusCode != nil, len(scanCandidates) > 0, nil, cfg)
	candidate.SelectionReason = prioritySelectionReason(&candidate, candidate.locatable)
	setPriorityEvidenceConfidence(&candidate, httpCurrent)
	return candidate
}

func scorePriorityServiceEntry(
	asset *db.Asset,
	service db.AssetServiceDetail,
	scanCandidates []db.AssetPriorityScanCandidate,
	riskSignals []db.AssetPriorityRiskSignal,
	findingSets ...[]db.AssetPriorityFinding,
) priorityEntryCandidate {
	cfg := DefaultAssetPriorityModelConfig()
	findings := []db.AssetPriorityFinding(nil)
	if len(findingSets) > 0 {
		findings = findingSets[0]
	}
	return scorePriorityServiceEntryWithConfig(asset, service, scanCandidates, riskSignals, findings, cfg)
}

func scorePriorityServiceEntryWithConfig(
	asset *db.Asset,
	service db.AssetServiceDetail,
	scanCandidates []db.AssetPriorityScanCandidate,
	riskSignals []db.AssetPriorityRiskSignal,
	findings []db.AssetPriorityFinding,
	cfgs ...AssetPriorityModelConfig,
) priorityEntryCandidate {
	cfg := resolvePriorityModelConfig(cfgs)
	if cfg.Algorithm == assetPriorityAlgorithmLegacyV2 {
		return scorePriorityServiceEntryLegacy(asset, service, scanCandidates, riskSignals, cfg)
	}
	observed := *asset
	observed.Type = "ip"
	observed.URL = ""
	observed.ServiceType = ""
	observed.StatusCode = nil
	observed.TLS = nil
	observed.Technologies = nil
	host := service.IP
	if host == "" {
		host = asset.IP
	}
	if host == "" {
		host = asset.Domain
	}
	observed.IP = host
	port := service.Port
	observed.Port = &port
	observed.OpenPorts = nil
	observed.ServiceName = service.ServiceName
	observed.ServiceProduct = service.Product
	observed.ServiceVersion = service.Version
	observed.ServiceCPE = service.CPE
	label := net.JoinHostPort(host, strconv.Itoa(service.Port)) + "/" + strings.ToLower(strings.TrimSpace(service.Protocol))
	serviceProducts := observedServicePriorityProducts(service)
	candidate := scorePriorityEntry(&observed, label, findings, scanCandidates, riskSignals, serviceProducts, cfg)
	serviceFields := priorityServiceProfileFields(service, host)
	candidate.ProfileCompleteness, candidate.MissingProfile = priorityProfileCompleteness(serviceFields, priorityServiceProfileWeights())
	candidate.EntryKind = "network_service"
	candidate.EntryKey = label
	candidate.Label = label
	candidate.EvidenceObservedAt = &service.LastSeen
	serviceCurrent := priorityServiceObservationIsCurrent(service.LastSeen, cfg)
	open := strings.EqualFold(strings.TrimSpace(service.State), "open")
	rating := 0
	if open {
		rating = 3
	}
	setPriorityExposure(candidate.ScoreComponents, rating, serviceCurrent,
		"port-level service observation; freshness window 7 days", service.LastSeen)
	if serviceCurrent && candidate.ProfileCompleteness == 100 {
		candidate.ProfileStatus = "current"
	} else if serviceCurrent {
		candidate.ProfileStatus = "incomplete"
	} else {
		candidate.ProfileStatus = "stale"
		candidate.MissingProfile = appendPriorityUnique(candidate.MissingProfile, "service_observation_stale")
	}
	candidate.ScoreComponents["profile_fields"] = priorityServiceProfileFieldEvidence(service, host, cfg)
	applyPriorityInspectionValue(&candidate, serviceCurrent, len(scanCandidates) > 0, nil, cfg)
	candidate.SelectionReason = prioritySelectionReason(&candidate, candidate.locatable)
	if !serviceCurrent {
		candidate.SelectionReason = "The port-level observation is stale; its inspection value reflects the need to refresh the service profile."
	} else if !open && candidate.ScoreBasis == "inspection_only" {
		candidate.SelectionReason = "The latest observation does not report an open service; it remains a low-conviction inspection candidate."
	}
	setPriorityEvidenceConfidence(&candidate, serviceCurrent)
	return candidate
}

func priorityEntryLocatable(asset *db.Asset, label string) bool {
	if strings.TrimSpace(label) != "" {
		return true
	}
	if asset == nil {
		return false
	}
	return strings.TrimSpace(asset.URL) != "" || strings.TrimSpace(asset.Domain) != "" ||
		strings.TrimSpace(asset.IP) != "" || strings.TrimSpace(asset.AppName) != "" ||
		strings.TrimSpace(asset.RootDomain) != ""
}

func markInheritedPriorityProducts(products []priorityObservedProduct) []priorityObservedProduct {
	out := make([]priorityObservedProduct, 0, len(products))
	for _, product := range products {
		if product.Product == "" {
			continue
		}
		if !strings.HasPrefix(product.Source, "inherited_") {
			product.Source = "inherited_" + product.Source
		}
		out = append(out, product)
	}
	return out
}

func priorityFindingClosed(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "resolved", "fixed", "false_positive", "ignored", "duplicate", "risk_accepted", "dismissed":
		return true
	default:
		return false
	}
}

func appendPriorityUnique(values []string, value string) []string {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

func priorityHTTPProfileWeights() map[string]int {
	return map[string]int{
		"host_or_url": 10, "http_status": 15, "page_title": 10,
		"web_technology": 20, "service_product": 15, "service_version": 15,
		"tls_fingerprint": 10, "web_server": 5,
	}
}

func priorityHTTPProfileFields(asset *db.Asset, observation db.AssetHTTPDetail, cfgs ...AssetPriorityModelConfig) map[string]bool {
	cfg := resolvePriorityModelConfig(cfgs)
	serverProduct, serverVersion := splitPriorityFingerprint(observation.Server)
	productPresent := strings.TrimSpace(asset.ServiceProduct) != "" ||
		strings.TrimSpace(asset.ServiceName) != "" || strings.TrimSpace(serverProduct) != ""
	versionPresent := strings.TrimSpace(asset.ServiceVersion) != "" || strings.TrimSpace(serverVersion) != ""
	current := priorityHTTPObservationIsCurrent(observation.ObservedAt, cfg)
	return map[string]bool{
		"host_or_url":     strings.TrimSpace(observation.URL) != "" || strings.TrimSpace(observation.FinalURL) != "" || strings.TrimSpace(asset.Domain) != "",
		"http_status":     observation.StatusCode != nil && current,
		"page_title":      strings.TrimSpace(asset.PageTitle) != "",
		"web_technology":  len(asset.Technologies) > 0,
		"service_product": productPresent,
		"service_version": versionPresent,
		"tls_fingerprint": len(observation.TLS) > 0 && current,
		"web_server":      strings.TrimSpace(observation.Server) != "",
	}
}

func priorityProfileFieldEvidence(asset *db.Asset, observation db.AssetHTTPDetail, cfgs ...AssetPriorityModelConfig) map[string]any {
	cfg := resolvePriorityModelConfig(cfgs)
	fields := priorityHTTPProfileFields(asset, observation, cfg)
	out := make(map[string]any, len(fields))
	for field, present := range fields {
		source := "asset_profile"
		status := "current"
		if field == "http_status" || (field == "web_server" && strings.TrimSpace(observation.Server) != "") {
			source = "asset_http_details"
			if !priorityHTTPObservationIsCurrent(observation.ObservedAt, cfg) {
				status = "stale"
			}
		}
		if field == "tls_fingerprint" {
			source = "asset_http_details.tls"
			if !priorityHTTPObservationIsCurrent(observation.ObservedAt, cfg) {
				status = "stale"
			}
		}
		if !present {
			status = "missing"
		}
		out[field] = map[string]any{"present": present, "source": source, "status": status}
	}
	return out
}

func priorityServiceProfileWeights() map[string]int {
	return map[string]int{
		"host_or_ip": 15, "open_ports": 20, "service_product": 20,
		"service_version": 25, "service_cpe": 20,
	}
}

func priorityServiceProfileFields(service db.AssetServiceDetail, host string) map[string]bool {
	return map[string]bool{
		"host_or_ip":      strings.TrimSpace(host) != "",
		"open_ports":      service.Port > 0,
		"service_product": strings.TrimSpace(service.Product) != "" || strings.TrimSpace(service.ServiceName) != "",
		"service_version": strings.TrimSpace(service.Version) != "",
		"service_cpe":     len(service.CPE) > 0,
	}
}

func priorityServiceProfileFieldEvidence(service db.AssetServiceDetail, host string, cfgs ...AssetPriorityModelConfig) map[string]any {
	cfg := resolvePriorityModelConfig(cfgs)
	fields := priorityServiceProfileFields(service, host)
	out := make(map[string]any, len(fields))
	for field, present := range fields {
		status := "current"
		if !present {
			status = "missing"
		} else if !priorityServiceObservationIsCurrent(service.LastSeen, cfg) {
			status = "stale"
		}
		out[field] = map[string]any{"present": present, "source": "asset_services", "status": status}
	}
	return out
}

func prioritySelectionReason(candidate *priorityEntryCandidate, locatable bool) string {
	if candidate == nil {
		return ""
	}
	if candidate.NeedsFindingReview {
		return "An active server-verified finding is linked to this entry; review its evidence before repeating discovery scans."
	}
	if !locatable || candidate.PriorityScore == nil {
		return "The entry has no usable host, URL, or host:port locator, so it cannot be prioritized for inspection yet."
	}
	hasRiskIntel := len(candidate.EvidenceRiskSignals) > 0
	switch candidate.ScoreBasis {
	case "risk_backed":
		if hasRiskIntel {
			return "Current entry-matched risk evidence supports this priority. External CVE intelligence is a supporting signal, not proof of exploitability."
		}
		return "Current weakness evidence linked to this entry supports this priority."
	case "inspection_only":
		if len(candidate.MissingProfile) > 0 {
			return "No current weakness evidence is linked yet; missing profile fields and inspection value make this a useful low-impact check target."
		}
		return "No current weakness evidence is linked yet; the entry remains inspectable and may yield new information from a low-impact check."
	default:
		return "The entry cannot be addressed with a concrete locator."
	}
}

// applyPriorityDiversity promotes at most two entries per asset before the
// remaining sorted candidates, preventing one host with many ports from
// consuming a small Top-K queue.
func applyPriorityDiversity(candidates []priorityEntryCandidate, cfgs ...AssetPriorityModelConfig) []priorityEntryCandidate {
	cfg := resolvePriorityModelConfig(cfgs)
	perAssetLimit := cfg.DiversityPerAsset
	if perAssetLimit < 1 {
		perAssetLimit = 2
	}
	if len(candidates) <= perAssetLimit {
		return candidates
	}
	out := make([]priorityEntryCandidate, 0, len(candidates))
	used := make([]bool, len(candidates))
	perAsset := make(map[int64]int)
	for i, candidate := range candidates {
		if perAsset[candidate.AssetID] >= perAssetLimit {
			continue
		}
		perAsset[candidate.AssetID]++
		used[i] = true
		out = append(out, candidate)
	}
	for i, candidate := range candidates {
		if !used[i] {
			out = append(out, candidate)
		}
	}
	return out
}

func splitPriorityCandidates(candidates []priorityEntryCandidate) (eligible, blocked []priorityEntryCandidate) {
	eligible = make([]priorityEntryCandidate, 0, len(candidates))
	blocked = make([]priorityEntryCandidate, 0)
	for _, candidate := range candidates {
		if candidate.EligibilityStatus == "blocked" {
			blocked = append(blocked, candidate)
		} else {
			eligible = append(eligible, candidate)
		}
	}
	return eligible, blocked
}

// priorityCandidatesBlock is the read-only Planner context injected at the end
// of every planning round. It reads stored snapshots and never recomputes or
// changes task scope.
func (t *ToolSet) priorityCandidatesBlock(ctx context.Context, limit int) string {
	if t == nil || t.as == nil || t.taskID <= 0 {
		return ""
	}
	if limit <= 0 {
		limit = 5
	}
	if limit > 8 {
		limit = 8
	}
	entries, _, err := t.as.ListAssetPriorityExplanations(t.taskID, 40, 0)
	if err != nil {
		return ""
	}
	if len(entries) == 0 {
		return ""
	}
	sort.SliceStable(entries, func(i, j int) bool {
		left, right := entries[i].EffectiveScore, entries[j].EffectiveScore
		if left == nil || right == nil {
			return left != nil
		}
		if *left != *right {
			return *left > *right
		}
		return entries[i].ScoreBasis == "risk_backed" && entries[j].ScoreBasis != "risk_backed"
	})
	assetIDs := make([]int64, 0, len(entries))
	seenAssets := make(map[int64]bool)
	for _, entry := range entries {
		if !seenAssets[entry.AssetID] {
			seenAssets[entry.AssetID] = true
			assetIDs = append(assetIDs, entry.AssetID)
		}
	}
	latestActions, _ := t.as.LatestAssetEntryActions(assetIDs)
	decisions, _ := t.as.ListAssetPriorityDecisions(t.taskID, 100)
	latestDecision := make(map[int64]db.AssetPriorityDecision)
	for _, decision := range decisions {
		if _, ok := latestDecision[decision.ScoreID]; !ok {
			latestDecision[decision.ScoreID] = decision
		}
	}
	entryAction := func(entry db.AssetPriorityExplanation) (string, time.Duration) {
		cfg, _, _ := loadPriorityModelConfigs(t.as)
		if strings.Contains(strings.ToLower(strings.Join(priorityExplanationReasons(entry.Reasons), " ")), "finding") {
			return "review_finding_evidence", cfg.cooldownDuration("service")
		}
		return priorityCooldownTarget(entry.EntryKind, cfg)
	}
	latestActionFor := func(entry db.AssetPriorityExplanation, actionType string) (db.AssetEntryAction, bool) {
		for _, key := range []string{
			fmt.Sprintf("%d|%s|%s|%s", entry.AssetID, entry.EntryKind, entry.EntryKey, actionType),
			fmt.Sprintf("%d|||%s", entry.AssetID, actionType),
		} {
			if action, ok := latestActions[key]; ok {
				return action, true
			}
		}
		prefix := fmt.Sprintf("%d|%s|%s|", entry.AssetID, entry.EntryKind, entry.EntryKey)
		var best db.AssetEntryAction
		found := false
		for key, action := range latestActions {
			if !strings.HasPrefix(key, prefix) {
				continue
			}
			if action.ActionType != actionType && !priorityActionCoversEntry(entry.EntryKind, action.CheckCategories) {
				continue
			}
			if !found || action.ExecutedAt.After(best.ExecutedAt) {
				best = action
				found = true
			}
		}
		if found {
			return best, true
		}
		return db.AssetEntryAction{}, false
	}
	var b strings.Builder
	b.WriteString("\n\n[Asset entry priority candidates — stored snapshots, top ")
	b.WriteString(strconv.Itoa(limit))
	b.WriteString("; no recomputation was started]\n")
	b.WriteString("These are the best current inspection targets inside the approved task scope. Ranking uses feedback-adjusted effective_score; risk_backed means current weakness evidence exists, while inspection_only (scaled below the 60-point high band) means the entry is worth a low-cost check. Use list_priority_entries for fresh snapshots, get_priority_explanation for one entry, and record_priority_decision when selecting, skipping, or choosing outside_queue. A blocked candidate is explanatory only and must not enter the executable queue.\n")
	writeBody := func(entry db.AssetPriorityExplanation, actionType string, cooldown time.Duration) {
		b.WriteString("\n   why: ")
		b.WriteString(priorityTrimText(strings.Join(priorityExplanationReasons(entry.Reasons), "; "), 320))
		missing := priorityExplanationMissing(entry.MissingData)
		if len(missing) > 0 {
			b.WriteString("\n   gaps: ")
			b.WriteString(priorityTrimText(strings.Join(missing, ", "), 180))
		}
		b.WriteString("\n   next: ")
		b.WriteString(actionType)
		if latest, ok := latestActionFor(entry, actionType); ok {
			b.WriteString(" | last_action=")
			b.WriteString(latest.Result)
			b.WriteString(" at ")
			b.WriteString(latest.ExecutedAt.UTC().Format(time.RFC3339))
			if latest.Result == "success_no_new_info" && time.Since(latest.ExecutedAt) < cooldown {
				b.WriteString(" (cooldown until ")
				b.WriteString(latest.ExecutedAt.Add(cooldown).UTC().Format(time.RFC3339))
				b.WriteString(")")
			}
			if latest.Result == "blocked" {
				b.WriteString(" (reason: ")
				reason := strings.TrimSpace(latest.ErrorText)
				if reason == "" {
					reason = "blocked by current task policy"
				}
				b.WriteString(priorityTrimText(reason, 160))
				b.WriteString(")")
			}
		}
		if decision, ok := latestDecision[entry.ScoreID]; ok {
			b.WriteString("\n   last_decision: ")
			b.WriteString(decision.Decision)
			if decision.ActionID != "" {
				b.WriteString(" action=")
				b.WriteString(decision.ActionID)
			}
			b.WriteString(" — ")
			b.WriteString(priorityTrimText(decision.Reason, 160))
			b.WriteString(" (")
			b.WriteString(decision.CreatedAt.UTC().Format(time.RFC3339))
			b.WriteString(")")
		}
		b.WriteString("\n")
	}
	writeHeader := func(entry db.AssetPriorityExplanation) {
		score := roundPriorityScore(*entry.EffectiveScore)
		raw := "-"
		if entry.PriorityScore != nil {
			raw = strconv.FormatFloat(roundPriorityScore(*entry.PriorityScore), 'f', 1, 64)
		}
		b.WriteString("score_id=")
		b.WriteString(strconv.FormatInt(entry.ScoreID, 10))
		b.WriteString(" asset_id=")
		b.WriteString(strconv.FormatInt(entry.AssetID, 10))
		b.WriteString(" ")
		b.WriteString(priorityTrimText(entry.Label, 120))
		b.WriteString(" | effective=")
		b.WriteString(strconv.FormatFloat(score, 'f', 1, 64))
		b.WriteString(" band=")
		b.WriteString(entry.EffectiveBand)
		b.WriteString(" raw=")
		b.WriteString(raw)
		b.WriteString(" basis=")
		b.WriteString(entry.ScoreBasis)
		b.WriteString(" kind=")
		b.WriteString(entry.EntryKind)
		if entry.Feedback != nil {
			b.WriteString(" feedback=")
			b.WriteString(entry.Feedback.Verdict)
			b.WriteString("(")
			b.WriteString(strconv.FormatFloat(entry.Feedback.Adjustment, 'f', 0, 64))
			b.WriteString(")")
		}
	}
	type blockedEntry struct {
		entry      db.AssetPriorityExplanation
		actionType string
		cooldown   time.Duration
	}
	written := 0
	perAsset := make(map[int64]int)
	blocked := make([]blockedEntry, 0, 5)
	for _, entry := range entries {
		if written >= limit {
			break
		}
		if entry.EffectiveScore == nil || perAsset[entry.AssetID] >= 2 {
			continue
		}
		actionType, cooldown := entryAction(entry)
		if latest, ok := latestActionFor(entry, actionType); ok &&
			latest.Result == "blocked" && time.Since(latest.ExecutedAt) <= time.Hour {
			if len(blocked) < 5 {
				blocked = append(blocked, blockedEntry{entry: entry, actionType: actionType, cooldown: cooldown})
			}
			continue
		}
		perAsset[entry.AssetID]++
		written++
		b.WriteString(strconv.Itoa(written))
		b.WriteString(". ")
		writeHeader(entry)
		writeBody(entry, actionType, cooldown)
	}
	for _, item := range blocked {
		b.WriteString("BLOCKED ")
		writeHeader(item.entry)
		writeBody(item.entry, item.actionType, item.cooldown)
	}
	if written == 0 && len(blocked) == 0 {
		return ""
	}
	return b.String()
}

func priorityExplanationReasons(raw json.RawMessage) []string {
	var rows []struct {
		SelectionReason string `json:"selection_reason"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil
	}
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		if value := strings.TrimSpace(row.SelectionReason); value != "" {
			out = append(out, value)
		}
	}
	return out
}

func priorityExplanationMissing(raw json.RawMessage) []string {
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	sort.Strings(out)
	return out
}

func priorityTrimText(value string, max int) string {
	value = strings.Join(strings.Fields(value), " ")
	runes := []rune(value)
	if max <= 0 || len(runes) <= max {
		return value
	}
	return string(runes[:max-1]) + "…"
}

func roundPriorityScore(value float64) float64 {
	return float64(int(value*10+0.5)) / 10
}

func matchingHTTPScanCandidates(observation db.AssetHTTPDetail, candidates []db.AssetPriorityScanCandidate, cfgs ...AssetPriorityModelConfig) []db.AssetPriorityScanCandidate {
	cfg := resolvePriorityModelConfig(cfgs)
	keys := map[string]bool{}
	for _, raw := range []string{observation.URL, observation.FinalURL} {
		if key := normalizePriorityURL(raw); key != "" {
			keys[strings.ToLower(key)] = true
		}
	}
	matched := make([]db.AssetPriorityScanCandidate, 0)
	for _, candidate := range candidates {
		if !priorityScanCandidateIsCurrent(candidate.CreatedAt, cfg) {
			continue
		}
		key := strings.TrimRight(strings.ToLower(strings.TrimSpace(candidate.AssetKey)), "/")
		if normalized := normalizePriorityURL(candidate.AssetKey); normalized != "" {
			key = strings.ToLower(normalized)
		}
		if keys[key] {
			matched = append(matched, candidate)
		}
	}
	return matched
}

func matchingServiceScanCandidates(service db.AssetServiceDetail, asset *db.Asset, candidates []db.AssetPriorityScanCandidate, cfgs ...AssetPriorityModelConfig) []db.AssetPriorityScanCandidate {
	cfg := resolvePriorityModelConfig(cfgs)
	host := service.IP
	if host == "" {
		host = asset.IP
	}
	if host == "" {
		host = asset.Domain
	}
	expected := strings.ToLower(net.JoinHostPort(host, strconv.Itoa(service.Port)) + "/" + strings.ToLower(strings.TrimSpace(service.Protocol)))
	matched := make([]db.AssetPriorityScanCandidate, 0)
	for _, candidate := range candidates {
		if priorityScanCandidateIsCurrent(candidate.CreatedAt, cfg) && strings.EqualFold(strings.TrimRight(strings.TrimSpace(candidate.AssetKey), "/"), expected) {
			matched = append(matched, candidate)
		}
	}
	return matched
}

// priorityFindingsForHTTP attaches a finding to a web endpoint only when the
// finding's bound traffic identifies that URL, or when the parent asset itself
// is that endpoint and the finding has no narrower endpoint reference.
func priorityFindingsForHTTP(asset *db.Asset, observation db.AssetHTTPDetail, findings []db.AssetPriorityFinding) []db.AssetPriorityFinding {
	if asset == nil || len(findings) == 0 {
		return nil
	}
	keys := map[string]bool{}
	for _, raw := range []string{observation.URL, observation.FinalURL} {
		if key := normalizePriorityURL(raw); key != "" {
			keys[strings.ToLower(key)] = true
		}
	}
	if len(keys) == 0 {
		return nil
	}
	assetKey := strings.ToLower(normalizePriorityURL(asset.URL))
	assetIsEndpoint := assetKey != "" && keys[assetKey]
	hostFallback := false
	if assetKey == "" {
		observedHost := ""
		for _, raw := range []string{observation.URL, observation.FinalURL} {
			if parsed, err := url.Parse(strings.TrimSpace(raw)); err == nil {
				observedHost = strings.ToLower(parsed.Hostname())
				break
			}
		}
		hostFallback = observedHost != "" &&
			(strings.EqualFold(observedHost, strings.TrimSpace(asset.Domain)) ||
				strings.EqualFold(observedHost, strings.TrimSpace(asset.IP)))
	}
	out := make([]db.AssetPriorityFinding, 0, len(findings))
	for _, finding := range findings {
		direct := false
		hasEndpointRef := false
		for _, raw := range finding.EndpointKeys {
			key := normalizePriorityURL(raw)
			if key == "" {
				continue
			}
			hasEndpointRef = true
			if keys[strings.ToLower(key)] {
				direct = true
				break
			}
		}
		if hasEndpointRef && !direct {
			continue
		}
		if !direct && !assetIsEndpoint && !hostFallback {
			continue
		}
		finding.InheritedFromAsset = !direct
		out = append(out, finding)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// priorityFindingsForService prevents an asset-level finding from spreading to
// every port. A finding with bound endpoint references must match this exact
// service key; a finding without references is inherited only when the parent
// asset itself identifies that port.
func priorityFindingsForService(asset *db.Asset, service db.AssetServiceDetail, findings []db.AssetPriorityFinding) []db.AssetPriorityFinding {
	if asset == nil || len(findings) == 0 {
		return nil
	}
	serviceHost := service.IP
	if serviceHost == "" {
		serviceHost = asset.IP
	}
	if serviceHost == "" {
		serviceHost = asset.Domain
	}
	parentMatches := asset.Port != nil && *asset.Port == service.Port
	if asset.URL != "" {
		if parsed, err := url.Parse(asset.URL); err == nil {
			port := parsed.Port()
			if port == "" {
				switch strings.ToLower(parsed.Scheme) {
				case "http":
					port = "80"
				case "https":
					port = "443"
				}
			}
			if parsedPort, err := strconv.Atoi(port); err == nil && parsedPort == service.Port {
				host := parsed.Hostname()
				if host == "" || serviceHost == "" || strings.EqualFold(host, serviceHost) {
					parentMatches = true
				}
			}
		}
	}
	out := make([]db.AssetPriorityFinding, 0, len(findings))
	for _, finding := range findings {
		direct := false
		hasEndpointRef := false
		for _, raw := range finding.EndpointKeys {
			key, ok := priorityServiceKeyFromEndpoint(raw)
			if !ok {
				continue
			}
			hasEndpointRef = true
			if strings.EqualFold(key, priorityServiceEntryKey(serviceHost, service)) {
				direct = true
				break
			}
		}
		if hasEndpointRef && !direct {
			continue
		}
		if !direct && !parentMatches {
			continue
		}
		finding.InheritedFromAsset = !direct
		out = append(out, finding)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func priorityServiceEntryKey(host string, service db.AssetServiceDetail) string {
	return strings.ToLower(net.JoinHostPort(host, strconv.Itoa(service.Port)) + "/" + strings.ToLower(strings.TrimSpace(service.Protocol)))
}

// priorityObjectServiceKey accepts both an already formatted service key and
// a URL from captured traffic, deriving host:port/protocol from the URL.
func priorityServiceKeyFromEndpoint(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	if parsed, err := url.Parse(raw); err == nil && parsed.Host != "" && parsed.Scheme != "" {
		port := parsed.Port()
		if port == "" {
			switch strings.ToLower(parsed.Scheme) {
			case "http":
				port = "80"
			case "https":
				port = "443"
			}
		}
		if port != "" {
			return priorityServiceEntryKey(parsed.Hostname(), db.AssetServiceDetail{
				Port:     priorityPortNumber(port),
				Protocol: "tcp",
			}), true
		}
	}
	lower := strings.ToLower(raw)
	if strings.Contains(lower, "/") && strings.Contains(lower, ":") {
		return lower, true
	}
	return "", false
}

func priorityPortNumber(raw string) int {
	port, _ := strconv.Atoi(raw)
	return port
}

func matchingServiceRiskSignals(service db.AssetServiceDetail, signals []db.AssetPriorityRiskSignal, cfgs ...AssetPriorityModelConfig) []db.AssetPriorityRiskSignal {
	cfg := resolvePriorityModelConfig(cfgs)
	matched := make([]db.AssetPriorityRiskSignal, 0)
	for _, signal := range signals {
		if !priorityRiskSignalIsCurrent(signal.UpdatedAt, cfg) {
			continue
		}
		if rating, _ := riskSignalRating(signal, service); rating > 0 {
			matched = append(matched, signal)
		}
	}
	return matched
}

func riskSignalRating(signal db.AssetPriorityRiskSignal, service db.AssetServiceDetail) (rating int, exactVersion bool) {
	match, ok := evaluatePriorityRiskSignal(signal, observedServicePriorityProducts(service))
	if !ok {
		return 0, false
	}
	return match.Rating, match.ExactVersion
}

func cpeIdentity(cpe string) (vendor, product, version string) {
	parts := strings.Split(strings.TrimSpace(strings.ToLower(cpe)), ":")
	switch {
	case len(parts) >= 6 && parts[0] == "cpe" && parts[1] == "2.3":
		return parts[3], parts[4], parts[5]
	case len(parts) >= 5 && parts[0] == "cpe" && strings.HasPrefix(parts[1], "/"):
		return parts[2], parts[3], parts[4]
	case len(parts) >= 4 && parts[0] == "cpe" && strings.HasPrefix(parts[1], "/"):
		return parts[2], parts[3], ""
	default:
		return "", "", ""
	}
}

type priorityObservedProduct struct {
	Vendor  string
	Product string
	Version string
	Source  string
}

type priorityObservedExposure struct {
	Rating     int
	Applicable bool
	ObservedAt time.Time
	Reason     string
}

type priorityRiskMatch struct {
	Rating          int
	ExactVersion    bool
	MatchType       string
	RiskProduct     string
	ObservedProduct string
	ObservedSource  string
	ObservedVersion string
	RiskVersion     string
}

var priorityProductAliases = map[string]string{
	"iis":                           "internet-information-services-iis",
	"microsoft-iis":                 "internet-information-services-iis",
	"internet-information-services": "internet-information-services-iis",
	"apache-http-server":            "http-server",
	"apache-httpd":                  "http-server",
	"rails":                         "ruby-on-rails",
}

var priorityGenericProductTokens = map[string]bool{
	"a": true, "an": true, "and": true, "api": true, "apis": true, "app": true,
	"application": true, "apps": true, "audio": true, "automation": true, "basic": true,
	"center": true, "centre": true, "client": true, "cloud": true, "component": true,
	"config": true, "configuration": true, "content": true, "control": true, "core": true,
	"data": true, "database": true, "desktop": true, "driver": true, "edition": true,
	"endpoint": true, "engine": true, "enterprise": true, "file": true, "for": true,
	"framework": true, "gateway": true, "http": true, "https": true, "identity": true,
	"in": true, "library": true, "linux": true, "management": true, "manager": true,
	"media": true, "mobile": true, "module": true, "monitor": true, "monitoring": true,
	"network": true, "of": true, "on": true, "package": true, "panel": true,
	"platform": true, "plugin": true, "portal": true, "professional": true, "protocol": true,
	"proxy": true, "remote": true, "runtime": true, "security": true, "server": true,
	"service": true, "services": true, "software": true, "stack": true, "standard": true,
	"storage": true, "suite": true, "system": true, "systems": true, "the": true,
	"to": true, "tool": true, "tools": true, "unix": true, "update": true,
	"video": true, "virtual": true, "web": true,
}

func currentPriorityRiskSignals(signals []db.AssetPriorityRiskSignal, cfgs ...AssetPriorityModelConfig) []db.AssetPriorityRiskSignal {
	cfg := resolvePriorityModelConfig(cfgs)
	current := make([]db.AssetPriorityRiskSignal, 0, len(signals))
	for _, signal := range signals {
		if priorityRiskSignalIsCurrent(signal.UpdatedAt, cfg) {
			current = append(current, signal)
		}
	}
	return current
}

func assetPriorityExposure(httpDetail db.AssetHTTPDetail, hasHTTPDetail bool, services []db.AssetServiceDetail, cfgs ...AssetPriorityModelConfig) priorityObservedExposure {
	cfg := resolvePriorityModelConfig(cfgs)
	exposure := priorityObservedExposure{
		Reason: "No current direct HTTP observation or open network service is available for asset-level exposure.",
	}
	consider := func(rating int, observedAt time.Time, reason string) {
		if rating > exposure.Rating || (rating == exposure.Rating && observedAt.After(exposure.ObservedAt)) {
			exposure.Rating = rating
			exposure.Applicable = true
			exposure.ObservedAt = observedAt
			exposure.Reason = reason
		}
	}
	if hasHTTPDetail && httpDetail.StatusCode != nil && priorityHTTPObservationIsCurrent(httpDetail.ObservedAt, cfg) {
		consider(2, httpDetail.ObservedAt, "recent direct HTTP observation; freshness window 7 days")
	}
	for _, service := range services {
		if !priorityServiceObservationIsCurrent(service.LastSeen, cfg) {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(service.State), "open") {
			consider(3, service.LastSeen, "recent directly observed open network service; freshness window 7 days")
		}
	}
	return exposure
}

func applyPriorityObservedExposure(candidate *priorityEntryCandidate, exposure priorityObservedExposure, cfgs ...AssetPriorityModelConfig) {
	if candidate == nil {
		return
	}
	cfg := resolvePriorityModelConfig(cfgs)
	setPriorityExposure(candidate.ScoreComponents, exposure.Rating, exposure.Applicable, exposure.Reason, exposure.ObservedAt)
	recalculatePriorityCandidate(candidate, cfg)
}

func setAssetPrioritySelectionReason(candidate *priorityEntryCandidate, exposure priorityObservedExposure) {
	if candidate == nil {
		return
	}
	candidate.SelectionReason = prioritySelectionReason(candidate, candidate.locatable)
	hasImpact := priorityComponentApplicable(candidate.ScoreComponents, "impact")
	if hasImpact {
		candidate.SelectionReason += fmt.Sprintf(" Operator-rated business impact is %s/5.", formatPriorityRating(priorityComponentRating(candidate.ScoreComponents, "impact")))
	}
	if candidate.cooldownNote != "" {
		candidate.SelectionReason += " " + candidate.cooldownNote + "."
	}
}

// appendPriorityCooldownNote keeps the human-readable selection reason in sync
// with the cooldown that was applied to inspection_value. Entry scorers build
// their reason before the action-cooldown pass, so the note is appended once
// the action history has been applied.
func appendPriorityCooldownNote(candidate *priorityEntryCandidate) {
	if candidate == nil || candidate.cooldownNote == "" {
		return
	}
	if strings.Contains(candidate.SelectionReason, candidate.cooldownNote) {
		return
	}
	candidate.SelectionReason = strings.TrimSpace(candidate.SelectionReason + " " + candidate.cooldownNote + ".")
}

func recalculatePriorityCandidate(candidate *priorityEntryCandidate, cfgs ...AssetPriorityModelConfig) {
	if candidate == nil {
		return
	}
	cfg := resolvePriorityModelConfig(cfgs)
	if !candidate.locatable {
		clearPriorityScore(candidate)
		return
	}
	basis := "inspection_only"
	if priorityComponentApplicable(candidate.ScoreComponents, "weakness") {
		basis = "risk_backed"
	}
	if cfg.Algorithm == assetPriorityAlgorithmLegacyV2 {
		// Legacy v2 kept a hard applicability gate: only entries whose
		// applicable component weights reached 60 produced a score at all.
		weights := []struct {
			name   string
			weight int
		}{
			{"weakness", cfg.weight("risk_backed", "weakness")},
			{"exposure", cfg.weight("risk_backed", "exposure")},
			{"impact", cfg.weight("risk_backed", "impact")},
		}
		weighted, covered := 0, 0
		for _, component := range weights {
			if component.weight <= 0 {
				continue
			}
			setPriorityComponentWeight(candidate.ScoreComponents, component.name, component.weight)
			if !priorityComponentApplicable(candidate.ScoreComponents, component.name) {
				continue
			}
			rating := int(priorityComponentRating(candidate.ScoreComponents, component.name))
			weighted += rating * component.weight
			covered += component.weight
		}
		if covered < 60 {
			clearPriorityScore(candidate)
			return
		}
		score := float64(weighted) * 100 / float64(covered*5)
		if score < 0 {
			score = 0
		}
		if score > 100 {
			score = 100
		}
		candidate.ScoreBasis = basis
		candidate.PriorityScore = &score
		candidate.PriorityBand = cfg.band(&score)
		candidate.EffectiveScore = &score
		candidate.EffectiveBand = candidate.PriorityBand
		return
	}
	if cfg.Algorithm == assetPriorityAlgorithmBoundedV4 {
		recalculatePriorityCandidateBoundedV4(candidate, basis, cfg)
		return
	}
	weights := []struct {
		name   string
		weight int
	}{
		{"weakness", cfg.weight("risk_backed", "weakness")},
		{"exposure", cfg.weight("risk_backed", "exposure")},
		{"impact", cfg.weight("risk_backed", "impact")},
		{"inspection_value", cfg.weight("risk_backed", "inspection_value")},
	}
	if basis == "inspection_only" {
		weights = []struct {
			name   string
			weight int
		}{
			{"exposure", cfg.weight("inspection_only", "exposure")},
			{"impact", cfg.weight("inspection_only", "impact")},
			{"inspection_value", cfg.weight("inspection_only", "inspection_value")},
		}
	}
	weighted, covered := 0, 0
	for _, component := range weights {
		if component.weight <= 0 {
			continue
		}
		setPriorityComponentWeight(candidate.ScoreComponents, component.name, component.weight)
		if !priorityComponentApplicable(candidate.ScoreComponents, component.name) {
			continue
		}
		weighted += int(priorityComponentRating(candidate.ScoreComponents, component.name)) * component.weight
		covered += component.weight
	}
	if covered == 0 {
		clearPriorityScore(candidate)
		return
	}
	score := float64(weighted) * 100 / float64(covered*5)
	if basis == "inspection_only" && score > cfg.InspectionOnlyCap {
		score = cfg.InspectionOnlyCap
	}
	if score < 0 {
		score = 0
	}
	if score > 100 {
		score = 100
	}
	candidate.ScoreBasis = basis
	candidate.PriorityScore = &score
	candidate.PriorityBand = cfg.band(&score)
	candidate.EffectiveScore = &score
	candidate.EffectiveBand = candidate.PriorityBand
}

var priorityV4ComponentOrder = []string{"weakness", "exposure", "impact", "inspection_value"}

// recalculatePriorityCandidateBoundedV4 is the v4 fixed-denominator scorer.
// Every branch weight is a percentage share of the branch ceiling, missing
// evidence contributes zero (never a dynamic denominator that can lower the
// score when new evidence arrives), and the inspection-only ceiling is applied
// as a scale so inspection-only scores spread across 0..cap instead of piling
// up at the cap.
func recalculatePriorityCandidateBoundedV4(candidate *priorityEntryCandidate, basis string, cfg AssetPriorityModelConfig) {
	if candidate == nil {
		return
	}
	weights := cfg.Weights[basis]
	total := 0
	for _, name := range priorityV4ComponentOrder {
		if weight := weights[name]; weight > 0 {
			total += weight
		}
	}
	if total <= 0 {
		clearPriorityScore(candidate)
		return
	}
	ceiling := 100.0
	if basis == "inspection_only" {
		ceiling = cfg.InspectionOnlyCap
	}
	weighted := 0.0
	for _, name := range priorityV4ComponentOrder {
		weight := weights[name]
		if weight < 0 {
			weight = 0
		}
		component, _ := candidate.ScoreComponents[name].(map[string]any)
		if component == nil {
			component = map[string]any{"rating": nil, "applicable": false}
			candidate.ScoreComponents[name] = component
		}
		component["weight"] = weight
		value := 0.0
		if priorityComponentApplicable(candidate.ScoreComponents, name) {
			value = priorityComponentNormalized(candidate.ScoreComponents, name)
		}
		component["normalized"] = roundPriorityValue(value, 4)
		share := float64(weight) / float64(total) * value
		component["contribution"] = roundPriorityValue(share*ceiling, 2)
		weighted += share
	}
	score := roundPriorityValue(weighted*ceiling, 2)
	if score < 0 {
		score = 0
	}
	if score > ceiling {
		score = ceiling
	}
	candidate.ScoreBasis = basis
	candidate.PriorityScore = &score
	candidate.PriorityBand = cfg.band(&score)
	candidate.EffectiveScore = &score
	candidate.EffectiveBand = candidate.PriorityBand
}

func setPriorityComponentWeight(components map[string]any, name string, weight int) {
	component, _ := components[name].(map[string]any)
	if component == nil {
		return
	}
	component["weight"] = weight
}

func clearPriorityScore(candidate *priorityEntryCandidate) {
	if candidate == nil {
		return
	}
	candidate.PriorityScore = nil
	candidate.PriorityBand = "insufficient_data"
	candidate.ScoreBasis = "unobserved"
	candidate.EffectiveScore = nil
	candidate.EffectiveBand = "insufficient_data"
}

func priorityCooldownTarget(entryKind string, cfgs ...AssetPriorityModelConfig) (string, time.Duration) {
	cfg := resolvePriorityModelConfig(cfgs)
	switch entryKind {
	case "web_endpoint":
		return "refresh_http_observation", cfg.cooldownDuration("http")
	case "network_service":
		return "refresh_service_fingerprint", cfg.cooldownDuration("service")
	default:
		return "review_profile_gaps", cfg.cooldownDuration("profile")
	}
}

func priorityActionCoversEntry(entryKind string, categories []string) bool {
	relevant := map[string]map[string]bool{
		"web_endpoint": {
			"http_profile": true, "http_page": true, "status": true,
			"headers": true, "technology": true, "tls": true, "content": true,
		},
		"network_service": {
			"service_fingerprint": true, "banner": true, "version": true, "open_port": true,
		},
		"asset": {
			"profile_fields": true, "http_profile": true, "service_fingerprint": true,
			"technology": true, "tls": true,
		},
	}
	allowed := relevant[entryKind]
	for _, category := range categories {
		if allowed[strings.ToLower(strings.TrimSpace(category))] {
			return true
		}
	}
	return false
}

func priorityCooldownAction(actions map[string]db.AssetEntryAction, entryKind, expectedAction string) (db.AssetEntryAction, bool) {
	var best db.AssetEntryAction
	found := false
	for actionType, action := range actions {
		if actionType != expectedAction && !priorityActionCoversEntry(entryKind, action.CheckCategories) {
			continue
		}
		if !found || action.ExecutedAt.After(best.ExecutedAt) {
			best = action
			found = true
		}
	}
	return best, found
}

// priorityActionsForEntry selects the latest action per type for one entry.
// Actions recorded with an explicit entry identity apply only to that entry;
// legacy asset-wide records (empty identity) remain a fallback.
func priorityActionsForEntry(actions []db.AssetEntryAction, entryKind, entryKey string) map[string]db.AssetEntryAction {
	out := make(map[string]db.AssetEntryAction)
	for _, action := range actions {
		exact := action.EntryKind == entryKind && action.EntryKey == entryKey
		assetWide := action.EntryKind == "" && action.EntryKey == ""
		if !exact && !assetWide {
			continue
		}
		if current, ok := out[action.ActionType]; ok {
			currentExact := current.EntryKind == entryKind && current.EntryKey == entryKey
			if currentExact && !exact {
				continue
			}
			if currentExact == exact && !action.ExecutedAt.After(current.ExecutedAt) {
				continue
			}
		}
		out[action.ActionType] = action
	}
	return out
}

// applyPriorityInspectionValue turns missing/stale profile data, evidence gaps
// and recent no-information actions into a 0–5 inspection-value rating. Any
// located entry retains at least 1 so structural empty scores disappear.
func applyPriorityInspectionValue(
	candidate *priorityEntryCandidate,
	hasDirectObservation bool,
	hasScanCandidate bool,
	actions map[string]db.AssetEntryAction,
	cfgs ...AssetPriorityModelConfig,
) {
	if candidate == nil || !candidate.locatable {
		return
	}
	cfg := resolvePriorityModelConfig(cfgs)
	if cfg.Algorithm == assetPriorityAlgorithmLegacyV2 {
		return
	}
	if cfg.Algorithm == assetPriorityAlgorithmBoundedV4 {
		applyPriorityInspectionValueBoundedV4(candidate, hasDirectObservation, hasScanCandidate, actions, cfg)
		return
	}
	rating := 1
	breakdown := []map[string]any{{
		"factor": "located_entry", "points": 1,
		"reason": "host, URL, or host:port locator is available",
	}}
	missingPct := 100 - candidate.ProfileCompleteness
	missingPoints := 0
	switch {
	case missingPct >= 50:
		missingPoints = 3
	case missingPct >= 25:
		missingPoints = 2
	case missingPct > 0:
		missingPoints = 1
	}
	if missingPoints > 0 {
		rating += missingPoints
		breakdown = append(breakdown, map[string]any{
			"factor": "profile_gaps", "points": missingPoints,
			"reason": fmt.Sprintf("%d%% of weighted profile fields are missing", missingPct),
		})
	}
	stale := candidate.ProfileStatus == "stale"
	for _, field := range candidate.MissingProfile {
		if strings.HasSuffix(field, "_stale") {
			stale = true
		}
	}
	if stale {
		rating++
		breakdown = append(breakdown, map[string]any{
			"factor": "stale_evidence", "points": 1,
			"reason": "at least one source is outside its freshness window",
		})
	}
	if !hasDirectObservation {
		rating++
		breakdown = append(breakdown, map[string]any{
			"factor": "no_direct_observation", "points": 1,
			"reason": "no current HTTP or service observation is attached",
		})
	}
	if !hasScanCandidate && !hasDirectObservation {
		rating++
		breakdown = append(breakdown, map[string]any{
			"factor": "never_inspected", "points": 1,
			"reason": "no current scan candidate or structured observation covers this entry",
		})
	}
	lowerLabel := strings.ToLower(candidate.Label + " " + candidate.EntryKey)
	if (strings.Contains(lowerLabel, "admin") || strings.Contains(lowerLabel, "login") ||
		strings.Contains(lowerLabel, "console") || strings.Contains(lowerLabel, "portal")) &&
		(100-candidate.ProfileCompleteness) >= 25 {
		rating++
		breakdown = append(breakdown, map[string]any{
			"factor": "high_value_surface", "points": 1,
			"reason": "administrative or authentication surface still lacks profile evidence",
		})
	}
	actionType, cooldown := priorityCooldownTarget(candidate.EntryKind, cfg)
	if action, ok := priorityCooldownAction(actions, candidate.EntryKind, actionType); ok {
		age := time.Since(action.ExecutedAt)
		evidenceAfterAction := candidate.EvidenceObservedAt != nil && candidate.EvidenceObservedAt.After(action.ExecutedAt)
		switch {
		case action.Result == "blocked" && age <= time.Hour:
			candidate.BlockReason = strings.TrimSpace(action.ErrorText)
			if candidate.BlockReason == "" {
				candidate.BlockReason = "recent action was blocked by task policy"
			}
			breakdown = append(breakdown, map[string]any{
				"factor": "blocked_action", "points": 0,
				"reason": candidate.BlockReason,
			})
		case action.Result == "success_no_new_info" && age >= 0 && age < cooldown && !evidenceAfterAction:
			rating -= 2
			until := action.ExecutedAt.Add(cooldown)
			candidate.cooldownUntil = &until
			candidate.cooldownNote = fmt.Sprintf("Recent %s produced no new information; cooldown until %s", actionType, until.UTC().Format(time.RFC3339))
			breakdown = append(breakdown, map[string]any{
				"factor": "no_information_cooldown", "points": -2,
				"reason": candidate.cooldownNote, "until": until,
			})
		}
	}
	if rating < 1 {
		rating = 1
	}
	if rating > 5 {
		rating = 5
	}
	candidate.ScoreComponents["inspection_value"] = map[string]any{
		"weight": cfg.inspectionWeight(), "rating": rating, "applicable": true,
		"reason":    "inspection value from profile gaps, evidence freshness and action cooldown",
		"breakdown": breakdown,
	}
	recalculatePriorityCandidate(candidate, cfg)
}

// priorityCheapFingerprintFields are the profile fields that one low-cost
// follow-up check can usually resolve on a surface that is already observed:
// fetching an HTTP page yields status, title, technology and server banner,
// probing an open port yields product, version and CPE.
var priorityCheapFingerprintFields = map[string]bool{
	"http_status": true, "page_title": true, "web_technology": true, "web_server": true,
	"service_product": true, "service_version": true, "service_cpe": true,
}

// applyPriorityInspectionValueBoundedV4 turns profile gaps, observation state,
// freshness and action cooldown into a continuous 0-1 inspection value. The
// 1-5 rating is kept as a display projection (1 + 4 x value) so the detail
// panel stays comparable with earlier versions, but scoring uses the
// continuous value and never collapses distinct entries onto one rating.
//
// The value measures the expected information gain of the cheapest next check,
// so a profile gap only counts in full when a current observation proves the
// surface exists. An entry with no observation at all keeps half the gap
// weight: its next step is discovery, which costs more and is less certain to
// produce information than refreshing a live endpoint. Known live surfaces
// with missing fingerprints (no page title, technology, version or CPE) get
// extra weight because one cheap fetch fills them in.
func applyPriorityInspectionValueBoundedV4(
	candidate *priorityEntryCandidate,
	hasDirectObservation bool,
	hasScanCandidate bool,
	actions map[string]db.AssetEntryAction,
	cfg AssetPriorityModelConfig,
) {
	if candidate == nil || !candidate.locatable {
		return
	}
	gap := clampPriorityRatio(float64(100-candidate.ProfileCompleteness) / 100)
	stale := candidate.ProfileStatus == "stale"
	if !stale {
		for _, field := range candidate.MissingProfile {
			if strings.HasSuffix(field, "_stale") {
				stale = true
				break
			}
		}
	}
	surfaceFactor := 0.0
	switch {
	case hasDirectObservation:
		surfaceFactor = 1
	case stale:
		surfaceFactor = 0.5
	}
	weightedGap := gap * (0.5 + 0.5*surfaceFactor)
	unresolvedFingerprint := 0.0
	if hasDirectObservation {
		for _, field := range candidate.MissingProfile {
			if priorityCheapFingerprintFields[field] {
				unresolvedFingerprint = 1
				break
			}
		}
	}
	neverInspected := 0.0
	if !hasDirectObservation && !stale && !hasScanCandidate {
		neverInspected = 1
	}
	highValueSurface := 0.0
	lowerLabel := strings.ToLower(candidate.Label + " " + candidate.EntryKey)
	if gap >= 0.25 && (strings.Contains(lowerLabel, "admin") || strings.Contains(lowerLabel, "login") ||
		strings.Contains(lowerLabel, "console") || strings.Contains(lowerLabel, "portal")) {
		highValueSurface = 1
	}
	namedLocator := 0.0
	if !hasDirectObservation && priorityLocatorIsHostname(candidate.Label) {
		namedLocator = 1
	}
	rawPoints := 60*weightedGap + 15*unresolvedFingerprint + 15*boolPriorityValue(stale) +
		10*neverInspected + 10*highValueSurface + 5*namedLocator
	rawPoints = math.Min(100, rawPoints)
	breakdown := make([]map[string]any, 0, 7)
	addFactor := func(factor string, value, maxPoints float64, reason string) {
		breakdown = append(breakdown, map[string]any{
			"factor": factor, "value": roundPriorityValue(value, 3),
			"points": roundPriorityValue(value*maxPoints, 2), "max_points": maxPoints,
			"reason": reason,
		})
	}
	gapReason := fmt.Sprintf("%d%% of weighted profile fields are missing", 100-candidate.ProfileCompleteness)
	if !hasDirectObservation {
		if stale {
			gapReason += "; counted at 75% because the attached observation is stale"
		} else {
			gapReason += "; counted at 50% because no current observation proves the surface is live"
		}
	}
	addFactor("profile_gaps", weightedGap, 60, gapReason)
	addFactor("unresolved_fingerprint", unresolvedFingerprint, 15, "a current observation exists but cheap-to-resolve fields (status, title, technology, banner, product, version or CPE) are still missing")
	addFactor("stale_evidence", boolPriorityValue(stale), 15, "at least one attached source is outside its freshness window")
	addFactor("never_inspected", neverInspected, 10, "no scan candidate, direct or stale observation covers this entry")
	addFactor("high_value_surface", highValueSurface, 10, "an administrative or authentication surface still lacks profile evidence")
	addFactor("named_locator", namedLocator, 5, "a hostname locator allows a low-cost HTTP or TLS probe without first mapping ports")

	factor := 1.0
	actionType, cooldown := priorityCooldownTarget(candidate.EntryKind, cfg)
	if action, ok := priorityCooldownAction(actions, candidate.EntryKind, actionType); ok {
		age := time.Since(action.ExecutedAt)
		evidenceAfterAction := candidate.EvidenceObservedAt != nil && candidate.EvidenceObservedAt.After(action.ExecutedAt)
		switch {
		case action.Result == "blocked" && age <= time.Hour:
			candidate.BlockReason = strings.TrimSpace(action.ErrorText)
			if candidate.BlockReason == "" {
				candidate.BlockReason = "recent action was blocked by task policy"
			}
			breakdown = append(breakdown, map[string]any{
				"factor": "blocked_action", "points": 0, "max_points": 0,
				"reason": candidate.BlockReason,
			})
		case action.Result == "success_no_new_info" && age >= 0 && age < cooldown && !evidenceAfterAction:
			factor = 0.35
			until := action.ExecutedAt.Add(cooldown)
			candidate.cooldownUntil = &until
			candidate.cooldownNote = fmt.Sprintf("Recent %s produced no new information; cooldown until %s", actionType, until.UTC().Format(time.RFC3339))
			breakdown = append(breakdown, map[string]any{
				"factor": "no_information_cooldown", "multiplier": factor,
				"points": roundPriorityValue(-rawPoints*(1-factor), 2),
				"reason": candidate.cooldownNote, "until": until,
			})
		}
	}
	value := clampPriorityRatio(rawPoints * factor / 100)
	candidate.ScoreComponents["inspection_value"] = map[string]any{
		"weight": cfg.inspectionWeight(), "rating": roundPriorityValue(1+4*value, 2),
		"normalized": roundPriorityValue(value, 4), "applicable": true,
		"reason":    "continuous inspection value from actionable profile gaps, unresolved fingerprints, freshness, locator cost and action cooldown",
		"breakdown": breakdown,
	}
	recalculatePriorityCandidate(candidate, cfg)
}

func boolPriorityValue(value bool) float64 {
	if value {
		return 1
	}
	return 0
}

// priorityLocatorIsHostname reports whether the entry locator names a host
// rather than an IP address, so a direct HTTP/TLS probe is possible without a
// port scan.
func priorityLocatorIsHostname(label string) bool {
	host := strings.TrimSpace(label)
	if host == "" {
		return false
	}
	if strings.Contains(host, "://") {
		parsed, err := url.Parse(host)
		if err != nil {
			return false
		}
		host = parsed.Hostname()
	} else if splitHost, _, err := net.SplitHostPort(host); err == nil {
		host = splitHost
	} else if cut := strings.IndexAny(host, "/?#"); cut >= 0 {
		host = host[:cut]
	}
	host = strings.Trim(host, "[]")
	if host == "" || net.ParseIP(host) != nil || strings.ContainsAny(host, " \t") {
		return false
	}
	return strings.Contains(host, ".")
}

func observedAssetPriorityProducts(asset *db.Asset) []priorityObservedProduct {
	if asset == nil {
		return nil
	}
	out := make([]priorityObservedProduct, 0, len(asset.ServiceCPE)+len(asset.Technologies)+2)
	for _, cpe := range asset.ServiceCPE {
		out = appendPriorityObservedCPE(out, cpe, "asset_cpe")
	}
	if product, ok := priorityObservedProductFromParts("", asset.ServiceProduct, asset.ServiceVersion, "asset_service_product"); ok {
		out = appendPriorityObservedProduct(out, product)
	}
	for _, technology := range asset.Technologies {
		if product, ok := priorityObservedProductFromParts("", technology, "", "asset_technology"); ok {
			out = appendPriorityObservedProduct(out, product)
		}
	}
	for _, value := range []struct {
		raw    string
		source string
	}{
		{asset.WebServer, "asset_web_server"},
		{asset.ServiceName, "asset_service_name"},
		{asset.AppName, "asset_app_name"},
	} {
		if product, ok := priorityObservedProductFromParts("", value.raw, "", value.source); ok {
			out = appendPriorityObservedProduct(out, product)
		}
	}
	return out
}

func observedHTTPPriorityProducts(detail db.AssetHTTPDetail) []priorityObservedProduct {
	out := make([]priorityObservedProduct, 0, 2)
	name, version := splitPriorityFingerprint(detail.Server)
	lowerName := strings.ToLower(strings.TrimSpace(name))
	vendor := ""
	product := name
	switch {
	case lowerName == "apache" || lowerName == "apache2" || lowerName == "httpd":
		vendor, product = "apache", "http-server"
	case lowerName == "microsoft-iis" || lowerName == "iis":
		vendor, product = "microsoft", "internet-information-services-iis"
	case lowerName == "apache-coyote":
		vendor, product = "apache", "tomcat"
	}
	if product == "" {
		product = detail.Server
	}
	if observed, ok := priorityObservedProductFromParts(vendor, product, version, "http_server"); ok {
		out = appendPriorityObservedProduct(out, observed)
	} else if product, ok := priorityObservedProductFromParts("", detail.Server, "", "http_server"); ok {
		out = appendPriorityObservedProduct(out, product)
	}
	return out
}

func observedServicePriorityProducts(service db.AssetServiceDetail) []priorityObservedProduct {
	out := make([]priorityObservedProduct, 0, len(service.CPE)+2)
	for _, cpe := range service.CPE {
		out = appendPriorityObservedCPE(out, cpe, "service_cpe")
	}
	if product, ok := priorityObservedProductFromParts("", service.Product, service.Version, "service_product"); ok {
		out = appendPriorityObservedProduct(out, product)
	}
	if product, ok := priorityObservedProductFromParts("", service.ServiceName, "", "service_name"); ok {
		out = appendPriorityObservedProduct(out, product)
	}
	return out
}

func appendPriorityObservedCPE(out []priorityObservedProduct, cpe, source string) []priorityObservedProduct {
	vendor, product, version := cpeIdentity(cpe)
	if product == "" {
		return out
	}
	observed := priorityObservedProduct{
		Vendor:  normalizePrioritySoftwareName(vendor),
		Product: canonicalPriorityProduct(product),
		Version: normalizePriorityVersion(version),
		Source:  source,
	}
	return appendPriorityObservedProduct(out, observed)
}

func appendPriorityObservedProduct(out []priorityObservedProduct, observed priorityObservedProduct) []priorityObservedProduct {
	if observed.Product == "" {
		return out
	}
	for _, existing := range out {
		if existing.Vendor == observed.Vendor && existing.Product == observed.Product &&
			existing.Version == observed.Version && existing.Source == observed.Source {
			return out
		}
	}
	return append(out, observed)
}

func priorityObservedProductFromParts(vendor, product, version, source string) (priorityObservedProduct, bool) {
	product = strings.TrimSpace(product)
	if product == "" {
		return priorityObservedProduct{}, false
	}
	name, inferredVersion := splitPriorityFingerprint(product)
	if strings.TrimSpace(version) == "" {
		version = inferredVersion
	}
	name = canonicalPriorityProduct(name)
	if name == "" {
		return priorityObservedProduct{}, false
	}
	return priorityObservedProduct{
		Vendor:  normalizePrioritySoftwareName(vendor),
		Product: name,
		Version: normalizePriorityVersion(version),
		Source:  source,
	}, true
}

func splitPriorityFingerprint(raw string) (name, version string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	if index := strings.IndexAny(raw, ":/"); index > 0 {
		candidate := strings.TrimSpace(raw[index+1:])
		if parsed, ok := leadingPriorityVersion(candidate); ok {
			return strings.TrimSpace(raw[:index]), parsed
		}
	}
	return raw, ""
}

func leadingPriorityVersion(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	if raw[0] == 'v' || raw[0] == 'V' {
		raw = raw[1:]
	}
	if raw == "" || raw[0] < '0' || raw[0] > '9' {
		return "", false
	}
	index := 0
	for index < len(raw) {
		char := raw[index]
		if (char >= '0' && char <= '9') || (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
			char == '.' || char == '_' || char == '-' {
			index++
			continue
		}
		break
	}
	value := normalizePriorityVersion(strings.Trim(raw[:index], ".-_"))
	if value == "" {
		return "", false
	}
	return value, true
}

func normalizePriorityVersion(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.TrimPrefix(value, "v")
	if value == "" || value == "*" || value == "-" {
		return ""
	}
	return value
}

func normalizePrioritySoftwareName(value string) string {
	var builder strings.Builder
	lastDash := false
	for _, char := range strings.ToLower(strings.TrimSpace(value)) {
		switch {
		case unicode.IsLetter(char) || unicode.IsDigit(char):
			builder.WriteRune(char)
			lastDash = false
		case !lastDash:
			builder.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(builder.String(), "-")
}

func canonicalPriorityProduct(value string) string {
	normalized := normalizePrioritySoftwareName(value)
	if alias, ok := priorityProductAliases[normalized]; ok {
		return alias
	}
	return normalized
}

func evaluatePriorityRiskSignal(signal db.AssetPriorityRiskSignal, observed []priorityObservedProduct) (priorityRiskMatch, bool) {
	if len(observed) == 0 {
		return priorityRiskMatch{}, false
	}
	riskProducts := make([]priorityObservedProduct, 0, len(signal.CPEs)+1)
	for _, raw := range signal.CPEs {
		vendor, product, version := cpeIdentity(raw)
		if product == "" {
			continue
		}
		riskProducts = append(riskProducts, priorityObservedProduct{
			Vendor:  normalizePrioritySoftwareName(vendor),
			Product: canonicalPriorityProduct(product),
			Version: normalizePriorityVersion(version),
		})
	}
	if len(riskProducts) == 0 && strings.TrimSpace(signal.Product) != "" {
		if product, ok := priorityObservedProductFromParts(signal.Vendor, signal.Product, "", "risk_intel"); ok {
			riskProducts = append(riskProducts, product)
		}
	}
	best := priorityRiskMatch{}
	for _, risk := range riskProducts {
		if !priorityRiskProductIsSpecific(risk.Product, risk.Vendor) {
			continue
		}
		for _, candidate := range observed {
			if candidate.Product == "" {
				continue
			}
			if risk.Vendor != "" && candidate.Vendor != "" && risk.Vendor != candidate.Vendor {
				continue
			}
			matchType := matchPriorityProduct(risk.Product, candidate.Product, risk.Vendor)
			if matchType == "" {
				continue
			}
			rating := 2
			exactVersion := false
			if matchType == "exact" {
				matchType = "exact_product"
				rating = 3
				if risk.Version != "" && candidate.Version != "" {
					if !priorityVersionsCompatible(candidate.Version, risk.Version) {
						continue
					}
					exactVersion = true
					matchType = "exact_product_version"
					if priorityHighRiskSignal(signal) {
						rating = 4
					}
				}
			}
			matched := priorityRiskMatch{
				Rating:          rating,
				ExactVersion:    exactVersion,
				MatchType:       matchType,
				RiskProduct:     risk.Product,
				ObservedProduct: candidate.Product,
				ObservedSource:  candidate.Source,
				ObservedVersion: candidate.Version,
				RiskVersion:     risk.Version,
			}
			if priorityRiskMatchBetter(matched, best) {
				best = matched
			}
		}
	}
	if best.Rating == 0 {
		return priorityRiskMatch{}, false
	}
	return best, true
}

func priorityRiskMatchBetter(candidate, current priorityRiskMatch) bool {
	if candidate.Rating != current.Rating {
		return candidate.Rating > current.Rating
	}
	if candidate.ExactVersion != current.ExactVersion {
		return candidate.ExactVersion
	}
	return candidate.MatchType > current.MatchType
}

func priorityRiskProductIsSpecific(product, vendor string) bool {
	tokens := priorityProductTokens(product)
	if len(tokens) == 0 {
		return false
	}
	if len(tokens) == 1 {
		token := tokens[0]
		return !priorityGenericProductTokens[token] && !priorityTokenLooksNumeric(token)
	}
	for _, token := range tokens {
		if token == "" || priorityGenericProductTokens[token] || token == vendor || priorityTokenLooksNumeric(token) {
			continue
		}
		return true
	}
	// A multi-word product such as "HTTP Server" is still concrete when the
	// advisory also identifies its vendor (for example apache:http_server).
	return vendor != ""
}

func matchPriorityProduct(riskProduct, observedProduct, riskVendor string) string {
	risk := canonicalPriorityProduct(riskProduct)
	observed := canonicalPriorityProduct(observedProduct)
	if risk == "" || observed == "" {
		return ""
	}
	if risk == observed {
		return "exact"
	}
	riskTokens := priorityProductTokens(risk)
	observedTokens := priorityProductTokens(observed)
	if riskVendor != "" {
		riskTokens = stripPriorityVendor(riskTokens, riskVendor)
		observedTokens = stripPriorityVendor(observedTokens, riskVendor)
	}
	if len(riskTokens) == 0 || len(observedTokens) == 0 {
		return ""
	}
	if samePriorityTokens(riskTokens, observedTokens) {
		return "exact"
	}
	if len(riskTokens) < len(observedTokens) && priorityTokensContainAll(observedTokens, riskTokens) &&
		priorityExtraTokensAreQualifiers(observedTokens, riskTokens) && priorityTokensHaveSpecific(riskTokens, riskVendor) {
		return "product_family"
	}
	if len(observedTokens) < len(riskTokens) && priorityTokensContainAll(riskTokens, observedTokens) &&
		priorityExtraTokensAreNumeric(riskTokens, observedTokens) && priorityTokensHaveSpecific(observedTokens, riskVendor) {
		return "product_family"
	}
	return ""
}

func priorityProductTokens(product string) []string {
	parts := strings.Split(strings.Trim(product, "-"), "-")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func removePriorityToken(tokens []string, target string) []string {
	if target == "" {
		return tokens
	}
	out := make([]string, 0, len(tokens))
	for _, token := range tokens {
		if token != target {
			out = append(out, token)
		}
	}
	return out
}

func stripPriorityVendor(tokens []string, vendor string) []string {
	if vendor == "" || len(tokens) <= 1 {
		return tokens
	}
	filtered := removePriorityToken(tokens, vendor)
	if len(filtered) == 0 {
		return tokens
	}
	return filtered
}

func samePriorityTokens(left, right []string) bool {
	return len(left) == len(right) && priorityTokensContainAll(left, right)
}

func priorityTokensContainAll(haystack, needles []string) bool {
	for _, needle := range needles {
		found := false
		for _, token := range haystack {
			if token == needle {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func priorityExtraTokensAreQualifiers(tokens, required []string) bool {
	for _, token := range tokens {
		if priorityTokensContainAll(required, []string{token}) {
			continue
		}
		if priorityGenericProductTokens[token] || priorityTokenLooksNumeric(token) {
			continue
		}
		return false
	}
	return true
}

func priorityExtraTokensAreNumeric(tokens, required []string) bool {
	for _, token := range tokens {
		if priorityTokensContainAll(required, []string{token}) {
			continue
		}
		if !priorityTokenLooksNumeric(token) {
			return false
		}
	}
	return true
}

func priorityTokensHaveSpecific(tokens []string, vendor string) bool {
	for _, token := range tokens {
		if token == "" || token == vendor || priorityGenericProductTokens[token] || priorityTokenLooksNumeric(token) {
			continue
		}
		return true
	}
	return false
}

func priorityTokenLooksNumeric(token string) bool {
	if token == "" {
		return false
	}
	allDigits := true
	letters := 0
	for _, char := range token {
		if char >= '0' && char <= '9' {
			continue
		}
		allDigits = false
		if unicode.IsLetter(char) {
			letters++
			continue
		}
		return false
	}
	if allDigits {
		return true
	}
	// Windows release tokens such as 21h2/26h1 behave like version qualifiers.
	return len(token) >= 3 && len(token) <= 6 && token[0] >= '0' && token[0] <= '9' && letters == 1
}

func priorityVersionsCompatible(observed, risk string) bool {
	observed = normalizePriorityVersion(observed)
	risk = normalizePriorityVersion(risk)
	if observed == "" || risk == "" {
		return false
	}
	if observed == risk {
		return true
	}
	for _, separator := range []string{".", "-", "_"} {
		if strings.HasPrefix(observed, risk+separator) || strings.HasPrefix(risk, observed+separator) {
			return true
		}
	}
	return false
}

func priorityHighRiskSignal(signal db.AssetPriorityRiskSignal) bool {
	return signal.KEVAddedAt != "" || signal.CVSS >= 9 || signal.EPSS >= 0.5
}

func priorityRiskEvidence(signal db.AssetPriorityRiskSignal, match priorityRiskMatch) map[string]any {
	return map[string]any{
		"cve_id":               signal.CVEID,
		"severity":             signal.Severity,
		"cvss":                 signal.CVSS,
		"epss":                 signal.EPSS,
		"kev":                  signal.KEVAddedAt != "",
		"version_match":        match.ExactVersion,
		"match_type":           match.MatchType,
		"matched_risk_product": match.RiskProduct,
		"matched_observed":     match.ObservedProduct,
		"matched_source":       match.ObservedSource,
		"matched_observed_ver": match.ObservedVersion,
		"matched_risk_version": match.RiskVersion,
		"intel_updated_at":     signal.UpdatedAt,
		"disposition":          "supporting_threat_signal_not_confirmed_vulnerability",
	}
}

func priorityBand(score *float64, cfgs ...AssetPriorityModelConfig) string {
	cfg := resolvePriorityModelConfig(cfgs)
	return cfg.band(score)
}

func priorityRecommendedActions(candidate *priorityEntryCandidate) []map[string]any {
	if candidate == nil {
		return []map[string]any{}
	}
	decorate := func(action map[string]any) map[string]any {
		action["available"] = candidate.BlockReason == "" && candidate.cooldownUntil == nil
		if candidate.cooldownUntil != nil {
			action["cooldown_until"] = *candidate.cooldownUntil
			action["cooldown_note"] = candidate.cooldownNote
		}
		if candidate.BlockReason != "" {
			action["blocked_reason"] = candidate.BlockReason
		}
		return action
	}
	if candidate.NeedsFindingReview {
		return []map[string]any{decorate(map[string]any{
			"action_id": "review_finding_evidence", "purpose": "Review the linked finding and its proof before repeating discovery work.",
			"estimated_cost": "low", "risk_level": "low",
			"prerequisites":   []string{"finding remains active", "reviewer can access the current task scope"},
			"stop_conditions": []string{"finding is resolved, dismissed, or no longer linked to this asset"},
		})}
	}
	switch candidate.EntryKind {
	case "web_endpoint":
		return []map[string]any{decorate(map[string]any{
			"action_id": "refresh_http_observation", "purpose": "Refresh the endpoint's HTTP, TLS, and technology profile using the task's existing probe controls.",
			"estimated_cost": "low", "risk_level": "low",
			"prerequisites":   []string{"endpoint is still in the current approved task scope", "probe policy permits the request"},
			"stop_conditions": []string{"scope check fails", "probe policy blocks the request", "probe times out"},
		})}
	case "network_service":
		return []map[string]any{decorate(map[string]any{
			"action_id": "refresh_service_fingerprint", "purpose": "Refresh the service banner and version through the task's approved low-impact scan workflow.",
			"estimated_cost": "medium", "risk_level": "low",
			"prerequisites":   []string{"host and port remain in the current approved task scope", "scan policy permits service detection"},
			"stop_conditions": []string{"scope check fails", "scan policy blocks the probe", "runner is unavailable"},
		})}
	default:
		return []map[string]any{decorate(map[string]any{
			"action_id": "review_profile_gaps", "purpose": "Review missing technical profile fields and gather already available passive evidence.",
			"estimated_cost": "low", "risk_level": "low",
			"prerequisites":   []string{"evidence source belongs to the current task or approved company"},
			"stop_conditions": []string{"asset ownership or scope is ambiguous"},
		})}
	}
}

func applyPriorityBusinessImpact(candidate *priorityEntryCandidate, annotations map[string]db.AssetPriorityBusinessImpact, cfgs ...AssetPriorityModelConfig) {
	if candidate == nil {
		return
	}
	cfg := resolvePriorityModelConfig(cfgs)
	key := fmt.Sprintf("%d|%s|%s", candidate.AssetID, candidate.EntryKind, candidate.EntryKey)
	annotation, ok := annotations[key]
	weight := cfg.weight("risk_backed", "impact")
	if weight == 0 {
		weight = cfg.weight("inspection_only", "impact")
	}
	if weight == 0 {
		weight = 15
	}
	impact := map[string]any{"weight": weight, "rating": nil, "normalized": 0.0, "applicable": false, "reason": "operator impact label has not been reviewed"}
	if ok {
		impact["rating"] = annotation.Rating
		// v4 treats a 1/5 operator rating as neutral so labelling an asset as
		// low impact never dilutes its existing weakness evidence.
		impact["normalized"] = clampPriorityRatio(float64(annotation.Rating-1) / 4)
		impact["applicable"] = true
		impact["rationale"] = annotation.Rationale
		impact["updated_at"] = annotation.UpdatedAt
		impact["updated_by"] = annotation.ActorName
		candidate.MissingProfile = removePriorityValue(candidate.MissingProfile, "business_impact")
		candidate.SelectionReason += fmt.Sprintf(" Operator-rated business impact is %d/5.", annotation.Rating)
	}
	candidate.ScoreComponents["impact"] = impact
	if !ok {
		return
	}
	recalculatePriorityCandidate(candidate, cfg)
}

func priorityComponentRating(components map[string]any, name string) float64 {
	component, _ := components[name].(map[string]any)
	switch value := component["rating"].(type) {
	case int:
		return float64(value)
	case int64:
		return float64(value)
	case float32:
		return float64(value)
	case float64:
		return value
	default:
		return 0
	}
}

// priorityComponentNormalized returns the component's 0-1 value used by the
// fixed-denominator v4 scorer. Components written by v4 carry an explicit
// normalized value; older rows fall back to rating/5 so the helper stays
// usable when reading stored v3 snapshots.
func priorityComponentNormalized(components map[string]any, name string) float64 {
	component, _ := components[name].(map[string]any)
	if component == nil {
		return 0
	}
	switch value := component["normalized"].(type) {
	case float64:
		return clampPriorityRatio(value)
	case float32:
		return clampPriorityRatio(float64(value))
	case int:
		return clampPriorityRatio(float64(value))
	}
	return clampPriorityRatio(priorityComponentRating(components, name) / 5)
}

func priorityComponentApplicable(components map[string]any, name string) bool {
	component, _ := components[name].(map[string]any)
	applicable, _ := component["applicable"].(bool)
	return applicable
}

func removePriorityValue(values []string, target string) []string {
	filtered := values[:0]
	for _, value := range values {
		if value != target {
			filtered = append(filtered, value)
		}
	}
	return filtered
}

func latestPriorityEvidence(findings []db.AssetPriorityFinding, candidates []db.AssetPriorityScanCandidate) *time.Time {
	var latest time.Time
	for _, finding := range findings {
		if finding.CreatedAt.After(latest) {
			latest = finding.CreatedAt
		}
	}
	for _, candidate := range candidates {
		if candidate.CreatedAt.After(latest) {
			latest = candidate.CreatedAt
		}
	}
	if latest.IsZero() {
		return nil
	}
	return &latest
}

func latestPriorityTime(current *time.Time, candidate time.Time) *time.Time {
	if candidate.IsZero() {
		return current
	}
	if current == nil || candidate.After(*current) {
		value := candidate
		return &value
	}
	return current
}

func severityRating(severity string) int {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "critical", "high":
		return 5
	case "medium":
		return 4
	case "low":
		return 3
	default:
		return 3
	}
}

// severityValue is the v4 continuous strength of one weakness item. Unlike the
// v3 1-5 rating it keeps critical, high, medium and low apart so that a single
// unverified finding no longer scores the same as several strong signals.
func severityValue(severity string) float64 {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "critical":
		return 1.0
	case "high":
		return 0.9
	case "medium":
		return 0.72
	case "low":
		return 0.45
	case "info", "informational", "none":
		return 0.2
	default:
		return 0.3
	}
}

// priorityRiskRatingValue maps the strict product/version match rating from
// evaluatePriorityRiskSignal onto the v4 weakness scale. External CVE intel
// stays a supporting signal: even an exact-version high-risk match is capped
// below a server-verified critical finding.
func priorityRiskRatingValue(rating int) float64 {
	switch rating {
	case 4:
		return 0.8
	case 3:
		return 0.55
	case 2:
		return 0.35
	default:
		return 0.2
	}
}

type priorityWeaknessItem struct {
	Key    string
	Source string
	Value  float64
	Detail map[string]any
}

func dedupePriorityWeaknessItems(items []priorityWeaknessItem) []priorityWeaknessItem {
	if len(items) < 2 {
		return items
	}
	seen := make(map[string]bool, len(items))
	out := make([]priorityWeaknessItem, 0, len(items))
	for _, item := range items {
		if item.Key != "" && seen[item.Key] {
			continue
		}
		if item.Key != "" {
			seen[item.Key] = true
		}
		out = append(out, item)
	}
	return out
}

// priorityWeaknessFromEvidence takes the strongest current item and adds a
// small, bounded bonus for additional independent items. Duplicates are
// removed before this call so re-ingesting the same evidence cannot inflate
// the score, and the bonus stops after two supporting items.
func priorityWeaknessFromEvidence(items []priorityWeaknessItem) (value, bonus float64, breakdown []map[string]any) {
	breakdown = make([]map[string]any, 0, len(items))
	if len(items) == 0 {
		return 0, 0, breakdown
	}
	order := make([]int, len(items))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool {
		return items[order[i]].Value > items[order[j]].Value
	})
	supporting := 0
	for position, index := range order {
		item := items[index]
		row := map[string]any{"source": item.Source, "value": roundPriorityValue(item.Value, 4)}
		for key, val := range item.Detail {
			row[key] = val
		}
		switch {
		case position == 0:
			row["role"] = "strongest"
		case item.Value >= 0.3 && supporting < 2:
			supporting++
			row["role"] = "corroboration"
		default:
			row["role"] = "not_counted"
		}
		breakdown = append(breakdown, row)
	}
	bonus = 0.04 * float64(supporting)
	value = items[order[0]].Value + bonus
	if value > 1 {
		value = 1
	}
	return value, bonus, breakdown
}

func roundPriorityValue(value float64, digits int) float64 {
	if digits < 0 {
		return value
	}
	factor := math.Pow(10, float64(digits))
	return math.Round(value*factor) / factor
}

func clampPriorityRatio(value float64) float64 {
	if math.IsNaN(value) || value < 0 {
		return 0
	}
	if value > 1 {
		return 1
	}
	return value
}

func formatPriorityRating(value float64) string {
	rounded := roundPriorityValue(value, 2)
	return strconv.FormatFloat(rounded, 'f', -1, 64)
}

func assetProfileFields(asset *db.Asset) (map[string]bool, map[string]int) {
	if asset.URL != "" || asset.ServiceType == "http" || asset.Type == "endpoint" {
		return map[string]bool{
			"host_or_url":     asset.Domain != "" || asset.IP != "" || asset.URL != "",
			"http_status":     asset.StatusCode != nil,
			"page_title":      asset.PageTitle != "",
			"web_technology":  len(asset.Technologies) > 0,
			"service_product": asset.ServiceProduct != "" || asset.ServiceName != "",
			"service_version": asset.ServiceVersion != "",
			"tls_fingerprint": len(asset.TLS) > 0,
			"web_server":      asset.WebServer != "",
		}, map[string]int{"host_or_url": 10, "http_status": 15, "page_title": 10, "web_technology": 20, "service_product": 15, "service_version": 15, "tls_fingerprint": 10, "web_server": 5}
	}
	if asset.Type == "ip" || asset.Port != nil || len(asset.OpenPorts) > 0 {
		return map[string]bool{
			"host_or_ip":      asset.IP != "" || asset.Domain != "",
			"open_ports":      asset.Port != nil || len(asset.OpenPorts) > 0,
			"service_product": asset.ServiceProduct != "" || asset.ServiceName != "",
			"service_version": asset.ServiceVersion != "",
			"service_cpe":     len(asset.ServiceCPE) > 0,
			"tls_fingerprint": len(asset.TLS) > 0,
		}, map[string]int{"host_or_ip": 15, "open_ports": 20, "service_product": 20, "service_version": 20, "service_cpe": 15, "tls_fingerprint": 10}
	}
	return map[string]bool{
		"host_or_domain":  asset.Domain != "" || asset.IP != "",
		"dns_record":      asset.RecordType != "" || len(asset.RecordValue) > 0,
		"web_technology":  len(asset.Technologies) > 0,
		"http_status":     asset.StatusCode != nil,
		"tls_fingerprint": len(asset.TLS) > 0,
		"web_server":      asset.WebServer != "",
	}, map[string]int{"host_or_domain": 15, "dns_record": 15, "web_technology": 25, "http_status": 15, "tls_fingerprint": 15, "web_server": 10}
}

func normalizePriorityURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	u.Path = strings.TrimRight(u.Path, "/")
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String()
}
