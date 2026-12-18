package assetplane

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	PlaneExternal = "external"

	ModeObservation  = "observation"
	ModeDelta        = "delta"
	ModeFullSnapshot = "full_snapshot"

	OnErrorContinue = "continue"
	OnErrorAbort    = "abort"

	StatusCreated   = "created"
	StatusUpdated   = "updated"
	StatusUnchanged = "unchanged"
	StatusLinked    = "linked"
	StatusCandidate = "candidate"
	StatusConflict  = "conflict"
	StatusStale     = "stale"
	StatusDeleted   = "deleted"
	StatusRejected  = "rejected"

	StrengthStable       = "stable"
	StrengthCorroborated = "corroborated"
	StrengthLocator      = "locator"

	PolicyScalar      = "scalar"
	PolicySetUnion    = "set_union"
	PolicySnapshotSet = "snapshot_set"
	PolicyImmutable   = "immutable"

	RelationStateObserved  = "observed"
	RelationStateInferred  = "inferred"
	RelationStateCandidate = "candidate"
)

const (
	MaxBatchItems       = 2000
	MaxAIToolItems      = 200
	MaxAIToolRelations  = 400
	MaxRelationsPerItem = 32
	MaxBatchRelations   = 2000
	MaxFieldStringLen   = 4096
	MaxEvidenceValueLen = 2048
	MaxEvidenceTotalLen = 16 * 1024
	MaxFutureSkew       = 5 * time.Minute
	SnapshotTTL         = 24 * time.Hour
)

// IngestContext is trusted, server-injected provenance and authorization. It
// is never accepted from a model or an HTTP request body.
type IngestContext struct {
	SourceKind          string    `json:"-"`
	SourceID            string    `json:"-"`
	ActorKind           string    `json:"-"`
	ActorID             string    `json:"-"`
	TaskID              int64     `json:"-"`
	JobID               int64     `json:"-"`
	RunID               int64     `json:"-"`
	Method              string    `json:"-"`
	Now                 time.Time `json:"-"`
	DryRun              bool      `json:"-"`
	AllowedCompanies    []int64   `json:"-"`
	RestrictByCompanies bool      `json:"-"`
	JobNetworkScopeID   *int64    `json:"-"`
	// LegacyProvenance carries trusted provenance from existing external
	// producers into the compatibility adapter. It is never accepted from a
	// model or HTTP request body.
	LegacyProvenance *LegacyProvenance `json:"-"`
}

// LegacyProvenance preserves the external asset_provenance metadata that the
// pre-unification writers recorded. External callers must not expose this to
// untrusted input.
type LegacyProvenance struct {
	SourceKind       string
	SourceRef        string
	Engine           string
	ExternalID       string
	Confidence       string
	Metadata         map[string]any
	SourceObservedAt *time.Time
}

// IngestBatch is the single input contract for all asset producers.
type IngestBatch struct {
	Plane          string           `json:"plane,omitempty"`
	CompanyID      int64            `json:"company_id,omitempty"`
	NetworkScopeID int64            `json:"network_scope_id,omitempty"`
	Mode           string           `json:"mode,omitempty"`
	Snapshot       *SnapshotRef     `json:"snapshot,omitempty"`
	IdempotencyKey string           `json:"idempotency_key,omitempty"`
	OnError        string           `json:"on_error,omitempty"`
	DryRun         bool             `json:"dry_run,omitempty"`
	Items          []IngestItem     `json:"items"`
	Relations      []IngestRelation `json:"relations,omitempty"`
	// LegacyAuth is a trusted in-process side channel used only by the
	// compatibility adapter for the external insert_assets tool. It is never
	// accepted from HTTP JSON or model-visible tool input, and is not part of
	// payload hashing.
	LegacyAuth [][]map[string]any `json:"-"`
}

// SnapshotRef identifies one chunk of a complete snapshot.
type SnapshotRef struct {
	Key        string   `json:"key"`
	ChunkIndex int      `json:"chunk_index"`
	ChunkCount int      `json:"chunk_count"`
	StaleKinds []string `json:"stale_kinds,omitempty"`
	Final      bool     `json:"final,omitempty"`
	// StartedAt is the producer's snapshot cutoff. It is fixed by the first
	// chunk; later chunks must send the same value when they send it at all.
	StartedAt *time.Time `json:"started_at,omitempty"`
}

// IngestItem is one normalized observation/update/delete request.
type IngestItem struct {
	ClientID    string         `json:"client_id,omitempty"`
	Kind        string         `json:"kind"`
	TargetRefID int64          `json:"target_ref_id,omitempty"`
	Action      string         `json:"action,omitempty"`
	Identifiers map[string]any `json:"identifiers,omitempty"`
	Fields      map[string]any `json:"fields,omitempty"`
	Evidence    map[string]any `json:"evidence,omitempty"`
	Confidence  *float64       `json:"confidence,omitempty"`
	ObservedAt  *time.Time     `json:"observed_at,omitempty"`
}

// IngestRelation connects two objects in the same batch or an existing ref.
type IngestRelation struct {
	FromClientID string         `json:"from_client_id,omitempty"`
	ToClientID   string         `json:"to_client_id,omitempty"`
	ToRefID      int64          `json:"to_ref_id,omitempty"`
	FromRefID    int64          `json:"from_ref_id,omitempty"`
	Kind         string         `json:"kind"`
	Direction    string         `json:"direction,omitempty"`
	State        string         `json:"state,omitempty"`
	Confidence   *float64       `json:"confidence,omitempty"`
	Evidence     map[string]any `json:"evidence,omitempty"`
}

// IngestResult is persisted (redacted) for audit and idempotent replay.
type IngestResult struct {
	BatchID    int64              `json:"batch_id"`
	SnapshotID int64              `json:"snapshot_id,omitempty"`
	Plane      string             `json:"plane"`
	Counts     map[string]int     `json:"counts"`
	Items      []IngestItemResult `json:"items"`
	Replayed   bool               `json:"replayed,omitempty"`
	Warnings   []string           `json:"warnings,omitempty"`
}

// IngestItemResult is the per-ordinal result returned to callers.
type IngestItemResult struct {
	Index       int      `json:"index"`
	ClientID    string   `json:"client_id,omitempty"`
	Kind        string   `json:"kind,omitempty"`
	Status      string   `json:"status"`
	RefID       int64    `json:"ref_id,omitempty"`
	CandidateID int64    `json:"candidate_id,omitempty"`
	Replayed    bool     `json:"replayed,omitempty"`
	Warnings    []string `json:"warnings,omitempty"`
}

// IngestError is a stable, redacted domain error.
type IngestError struct {
	Code    string
	Message string
}

func (e *IngestError) Error() string {
	if e == nil {
		return ""
	}
	if e.Code == "" {
		return e.Message
	}
	if e.Message == "" {
		return e.Code
	}
	return e.Code + ": " + e.Message
}

func IngestErrorf(code, format string, args ...any) *IngestError {
	return &IngestError{Code: code, Message: fmt.Sprintf(format, args...)}
}

func IsIngestError(err error, code string) bool {
	if err == nil {
		return false
	}
	var ie *IngestError
	return errors.As(err, &ie) && (code == "" || ie.Code == code)
}

func ValidPlane(plane string) bool {
	return plane == PlaneExternal || plane == PlaneIntranet || plane == PlaneCloud
}

func ValidMode(mode string) bool {
	return mode == ModeObservation || mode == ModeDelta || mode == ModeFullSnapshot
}

func ValidOnError(value string) bool {
	return value == OnErrorContinue || value == OnErrorAbort
}

// SourcePriority maps producer kinds to the field-claim priority table.
func SourcePriority(sourceKind string) int {
	switch strings.ToLower(strings.TrimSpace(sourceKind)) {
	case "manual", "operator_correction", "correction":
		return 100
	case "ad_directory", "entra_directory", "connector", "directory_connector":
		return 90
	case "scan_worker", "internal_scan", "scan", "scan_node", "external_scan":
		return 85
	case "operator_import", "scan_import", "file_import", "local_identity",
		"nat_view", "dhcp_lease", "api", "operator", "api_import":
		return 80
	case "agent", "ai", "llm":
		return 60
	case "passive", "third_party", "fofa", "hunter", "scopesentry":
		return 40
	default:
		return 80
	}
}

// SourceConfidenceCap caps caller confidence according to producer trust.
func SourceConfidenceCap(sourceKind string) float64 {
	switch SourcePriority(sourceKind) {
	case 100, 90, 85:
		return 1.0
	case 80:
		return 0.95
	case 60:
		return 0.85
	default:
		return 0.75
	}
}

// PrioritySourceKind normalizes the synthetic source kind used in
// asset_field_claims so store/connector sources map to the policy tiers.
func PrioritySourceKind(sourceKind string) string {
	switch strings.ToLower(strings.TrimSpace(sourceKind)) {
	case "ad_directory", "entra_directory":
		return sourceKind
	case "internal_scan", "scan_worker", "scan":
		return "scan_worker"
	case "agent", "ai":
		return "agent"
	case "manual", "operator_correction", "correction":
		return "manual"
	default:
		return "operator_import"
	}
}

// FieldPolicy returns the merge/projection policy for a canonical field.
func FieldPolicy(plane, kind, field string) string {
	switch field {
	case "object_guid", "sid", "domain_sid", "tenant_id", "object_id", "app_id",
		"device_id", "identity_source", "identity_kind", "registration_object_id",
		"service_principal_id":
		return PolicyImmutable
	case "ip_addresses", "mac_addresses", "critical_roles", "roles", "group_names",
		"groups", "technologies", "tech_stack", "bound_domains", "open_ports",
		"owners", "members", "member_of", "bindings", "permissions",
		"verified_domains", "redirect_uris", "cpe", "tags", "record_value":
		return PolicySetUnion
	}
	if plane == PlaneExternal {
		return PolicyScalar
	}
	if kind == "ad_domain" && field == "forest_root_domain" {
		return PolicyImmutable
	}
	return PolicyScalar
}

// ItemAssessment reports whether an otherwise-valid item has enough evidence
// to create a canonical object or should stay a candidate.
type ItemAssessment struct {
	Candidate       bool
	CandidateReason string
	Warnings        []string
}
