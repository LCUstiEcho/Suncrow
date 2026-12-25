// Package scan defines Suncrow's native scan-plane domain contract.
//
// The contract deliberately keeps scan jobs independent from agent tasks. A
// job may reference a task, but the scan queue, leases and result batches are
// owned by the scan plane. The types here mirror db/migrations/0036_scan_plane.sql
// and are shared by the database store and the read-only HTTP API.
package scan

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/LCUstiEcho/suncrow/scan/edge"
	"github.com/LCUstiEcho/suncrow/scan/ingest"
	"golang.org/x/net/idna"
)

const (
	JobStatusDraft      = "draft"
	JobStatusQueued     = "queued"
	JobStatusRunning    = "running"
	JobStatusPaused     = "paused"
	JobStatusCancelling = "cancelling"
	JobStatusCancelled  = "cancelled"
	JobStatusCompleted  = "completed"
	JobStatusPartial    = "partial"
	JobStatusFailed     = "failed"
)

const (
	StepStatusPending = "pending"
	StepStatusReady   = "ready"
	StepStatusRunning = "running"
	StepStatusDone    = "done"
	StepStatusFailed  = "failed"
	StepStatusSkipped = "skipped"
)

// MaxScanContentBytes bounds an operator-uploaded wordlist or single-file
// nuclei template. Content is downloaded by the claiming node on demand rather
// than embedded in work-item JSON, so the limit keeps transfers predictable.
const MaxScanContentBytes = 2 << 20

// Operator-managed content is referenced from stage params by id. The node
// downloads it immediately before the engine starts, so work-item JSON never
// carries file bodies and a remote node needs no shared volume.
const (
	ParamWordlistContentID  = "wordlist_content_id"
	ParamTemplateContentIDs = "template_content_ids"
	ParamWordlistProfile    = "wordlist_profile"
	WordlistProfileSmall    = "small"
	WordlistProfileBalanced = "balanced"
	// A single nuclei stage should stay reviewable; more than this is almost
	// always a template pack that belongs in its own workflow.
	MaxScanContentTemplatesPerStage = 50
)

const (
	WorkItemStatusPending   = "pending"
	WorkItemStatusLeased    = "leased"
	WorkItemStatusRunning   = "running"
	WorkItemStatusSucceeded = "succeeded"
	WorkItemStatusFailed    = "failed"
	WorkItemStatusExpired   = "expired"
	WorkItemStatusCancelled = "cancelled"
)

const (
	OriginManual   = "manual"
	OriginSchedule = "schedule"
)

const (
	AssetPlaneExternal = "external"
	AssetPlaneIntranet = "intranet"
)

const (
	TargetSourceManual       = "manual"
	TargetSourceAssetLibrary = "asset_library"
	TargetSourceFOFA         = "fofa"
	TargetSourceScopeSentry  = "scopesentry"
	TargetSourceAI           = "ai"
	TargetSourceRiskMatch    = "risk_match"
)

const (
	NodePlacementLocalOnly       = "local_only"
	NodePlacementLocalFirst      = "local_first"
	NodePlacementAuto            = "auto"
	NodePlacementRemoteOptimized = "remote_optimized"
	NodePlacementPinned          = "pinned"
)

const (
	NodeKindLocal  = "local"
	NodeKindRemote = "remote"
)

const (
	NodeDesiredActive      = "active"
	NodeDesiredDraining    = "draining"
	NodeDesiredMaintenance = "maintenance"
	NodeDesiredDisabled    = "disabled"
)

const (
	NodeStatusUnknown  = "unknown"
	NodeStatusOnline   = "online"
	NodeStatusDegraded = "degraded"
	NodeStatusOffline  = "offline"
)

const (
	RunStatusRunning   = "running"
	RunStatusSucceeded = "succeeded"
	RunStatusFailed    = "failed"
	RunStatusLost      = "lost"
	RunStatusCancelled = "cancelled"
)

const (
	CandidateStateNew       = "new"
	CandidateStateTriaged   = "triaged"
	CandidateStateVerifying = "verifying"
	CandidateStateConfirmed = "confirmed"
	CandidateStateRejected  = "rejected"
)

const (
	ScheduleRunFired          = "fired"
	ScheduleRunSkippedOverlap = "skipped_overlap"
	ScheduleRunSkippedMissed  = "skipped_missed"
	ScheduleRunBlockedScope   = "blocked_scope"
	ScheduleRunFailed         = "failed"
	ScheduleRunManual         = "manual"
)

// ErrStaleLease means a node returned work after its lease was superseded.
// Callers must reject the whole batch instead of writing observations.
var ErrStaleLease = errors.New("stale scan lease")

// ErrWorkItemMismatch means a result batch was addressed to another work item.
var ErrWorkItemMismatch = errors.New("scan result batch work item mismatch")

// Profile is a versioned, structured scan pipeline definition. Definition is
// data, never an executable shell string.
type Profile struct {
	ID          int64           `json:"id"`
	Name        string          `json:"name"`
	Version     int             `json:"version"`
	Description string          `json:"description"`
	Definition  json.RawMessage `json:"definition"`
	Enabled     bool            `json:"enabled"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

// Schedule creates jobs on a cron time slot. Scope is a target definition, not
// a permanent authorization: job creation must re-check operator-approved
// scope and snapshot the resolved scope on the job.
type Schedule struct {
	ID                  int64           `json:"id"`
	Name                string          `json:"name"`
	ProfileID           int64           `json:"profile_id"`
	CompanyID           *int64          `json:"company_id,omitempty"`
	Scope               json.RawMessage `json:"scope"`
	AssetPlane          string          `json:"asset_plane"`
	NetworkScopeID      *int64          `json:"network_scope_id,omitempty"`
	NodePlacement       string          `json:"node_placement"`
	PinnedNodeID        *int64          `json:"pinned_node_id,omitempty"`
	AllowRemoteOverflow bool            `json:"allow_remote_overflow"`
	CronExpr            string          `json:"cron_expr"`
	Timezone            string          `json:"timezone"`
	Enabled             bool            `json:"enabled"`
	NextRunAt           *time.Time      `json:"next_run_at,omitempty"`
	LastRunAt           *time.Time      `json:"last_run_at,omitempty"`
	GraceSeconds        int             `json:"grace_seconds"`
	MissedPolicy        string          `json:"missed_policy"`
	OverlapPolicy       string          `json:"overlap_policy"`
	MaxRuntimeSeconds   int             `json:"max_runtime_seconds"`
	CreatedBy           string          `json:"created_by"`
	UpdatedBy           string          `json:"updated_by"`
	CreatedAt           time.Time       `json:"created_at"`
	UpdatedAt           time.Time       `json:"updated_at"`
	DeletedAt           *time.Time      `json:"deleted_at,omitempty"`
}

// Built-in maintenance schedule keys and recorded run statuses.
const (
	MaintenanceKeyAutoScreenshot = "auto-screenshot"
	MaintenanceKeyAssetRefresh   = "asset-refresh"

	MaintenanceStatusOK     = "ok"
	MaintenanceStatusFailed = "failed"
)

// MaintenanceSchedule is a built-in recurring asset maintenance workflow
// (automatic screenshots, asset refresh). Unlike Schedule it does not pin a
// scan profile or target scope: every due pass claims whichever assets
// currently need the workflow, grouped by company.
type MaintenanceSchedule struct {
	Key                 string     `json:"key"`
	Name                string     `json:"name"`
	Description         string     `json:"description"`
	Enabled             bool       `json:"enabled"`
	CronExpr            string     `json:"cron_expr"`
	Timezone            string     `json:"timezone"`
	NodePlacement       string     `json:"node_placement"`
	PinnedNodeID        *int64     `json:"pinned_node_id,omitempty"`
	AllowRemoteOverflow bool       `json:"allow_remote_overflow"`
	NextRunAt           *time.Time `json:"next_run_at,omitempty"`
	LastRunAt           *time.Time `json:"last_run_at,omitempty"`
	LastStatus          string     `json:"last_status"`
	LastMessage         string     `json:"last_message"`
	LastJobs            int        `json:"last_jobs"`
	UpdatedBy           string     `json:"updated_by"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

// Job is one scan execution. Origin and TargetSource are independent: a manual
// job can target an imported asset set, and a scheduled job always has a
// schedule_id plus scheduled_for.
type Job struct {
	ID                  int64           `json:"id"`
	TaskID              *int64          `json:"task_id,omitempty"`
	CompanyID           *int64          `json:"company_id,omitempty"`
	AssetPlane          string          `json:"asset_plane"`
	NetworkScopeID      *int64          `json:"network_scope_id,omitempty"`
	Name                string          `json:"name"`
	ProfileID           *int64          `json:"profile_id,omitempty"`
	ProfileName         string          `json:"profile_name,omitempty"`
	Status              string          `json:"status"`
	Origin              string          `json:"origin"`
	TargetSource        string          `json:"target_source"`
	TargetSourceRef     json.RawMessage `json:"target_source_ref"`
	ScheduleID          *int64          `json:"schedule_id,omitempty"`
	ScheduledFor        *time.Time      `json:"scheduled_for,omitempty"`
	ScopeSnapshot       json.RawMessage `json:"scope_snapshot"`
	NodePlacement       string          `json:"node_placement"`
	PinnedNodeID        *int64          `json:"pinned_node_id,omitempty"`
	AllowRemoteOverflow bool            `json:"allow_remote_overflow"`
	Options             json.RawMessage `json:"options"`
	CreatedBy           string          `json:"created_by"`
	CreatedAt           time.Time       `json:"created_at"`
	StartedAt           *time.Time      `json:"started_at,omitempty"`
	FinishedAt          *time.Time      `json:"finished_at,omitempty"`
	Error               string          `json:"error"`
}

// JobFilter is the server-side filter for GET /api/scan/jobs.
type JobFilter struct {
	Status         string
	Origin         string
	TargetSource   string
	NodePlacement  string
	NodeID         int64
	ScheduleID     int64
	CompanyID      int64
	TaskID         int64
	AssetPlane     string
	NetworkScopeID int64
	Limit          int
	Offset         int
}

// JobProgress is the display rollup for a job list. It is computed from the
// work-item, observation and candidate tables, not from a stored counter.
type JobProgress struct {
	WorkItems     int            `json:"work_items"`
	WorkDone      int            `json:"work_done"`
	WorkSucceeded int            `json:"work_succeeded"`
	WorkFailed    int            `json:"work_failed"`
	Observations  int            `json:"observations"`
	Candidates    int            `json:"candidates"`
	Engines       []string       `json:"engines"`
	Nodes         []JobNodeUsage `json:"nodes,omitempty"`
}

// JobNodeUsage is the computed node placement history for one job. Runs are
// immutable execution snapshots, so this reflects where work actually ran
// rather than the schedule's placement choice.
type JobNodeUsage struct {
	NodeID    int64  `json:"node_id"`
	NodeName  string `json:"node_name"`
	NodeKind  string `json:"node_kind"`
	Runs      int    `json:"runs"`
	Running   int    `json:"running"`
	Succeeded int    `json:"succeeded"`
	Failed    int    `json:"failed"`
}

// AssetDiffSnapshot is the newest normalized observation for one asset in a
// scan job. Diffing uses this snapshot rather than the mutable asset table.
type AssetDiffSnapshot struct {
	Kind       string          `json:"kind"`
	ObservedAt time.Time       `json:"observed_at"`
	Data       json.RawMessage `json:"data"`
}

// AssetDiffFieldChange is one bounded field-level change inside an asset. The
// values are display summaries, while the snapshots remain the source of truth.
type AssetDiffFieldChange struct {
	Field  string `json:"field"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// AssetDiffItem is one added, changed or removed asset key between two jobs.
// Current is nil for removals and Base is nil for additions.
type AssetDiffItem struct {
	AssetKey         string                 `json:"asset_key"`
	Change           string                 `json:"change"`
	Changes          []AssetDiffFieldChange `json:"changes,omitempty"`
	ChangesTotal     int                    `json:"changes_total,omitempty"`
	ChangesTruncated bool                   `json:"changes_truncated,omitempty"`
	Current          *AssetDiffSnapshot     `json:"current,omitempty"`
	Base             *AssetDiffSnapshot     `json:"base,omitempty"`
}

// JobAssetDiff is the bounded, read-only comparison of two scan jobs. Counts
// cover every changed asset; Matched reflects the optional change/field filter
// and Items may be truncated by Limit.
type JobAssetDiff struct {
	JobID     int64           `json:"job_id"`
	BaseJobID int64           `json:"base_job_id"`
	Change    string          `json:"change,omitempty"`
	Field     string          `json:"field,omitempty"`
	Added     int             `json:"added"`
	Changed   int             `json:"changed"`
	Removed   int             `json:"removed"`
	Total     int             `json:"total"`
	Matched   int             `json:"matched"`
	Fields    []string        `json:"fields"`
	Limit     int             `json:"limit"`
	Truncated bool            `json:"truncated"`
	Items     []AssetDiffItem `json:"items"`
}

// ScheduleRun is the audit record for one schedule time slot.
type ScheduleRun struct {
	ID           int64     `json:"id"`
	ScheduleID   int64     `json:"schedule_id"`
	ScheduledFor time.Time `json:"scheduled_for"`
	State        string    `json:"state"`
	JobID        *int64    `json:"job_id,omitempty"`
	Reason       string    `json:"reason"`
	CreatedAt    time.Time `json:"created_at"`
}

// Step is one stage of a job. DependsOn is the authoritative ordering; Stage is
// a display and aggregation dimension.
type Step struct {
	ID        int64           `json:"id"`
	JobID     int64           `json:"job_id"`
	Stage     string          `json:"stage"`
	Ordinal   int             `json:"ordinal"`
	State     string          `json:"state"`
	DependsOn []int64         `json:"depends_on"`
	Config    json.RawMessage `json:"config"`
	CreatedAt time.Time       `json:"created_at"`
}

// WorkItem is the smallest retryable execution unit. A node claims one with a
// lease; result uploads carry lease_epoch and node_instance_id so a late result
// from an old instance is rejected.
type WorkItem struct {
	ID              int64           `json:"id"`
	JobID           int64           `json:"job_id"`
	StepID          int64           `json:"step_id"`
	Engine          string          `json:"engine"`
	InputKey        string          `json:"input_key"`
	Inputs          json.RawMessage `json:"inputs"`
	Params          json.RawMessage `json:"params"`
	State           string          `json:"state"`
	Priority        int             `json:"priority"`
	Attempt         int             `json:"attempt"`
	MaxAttempts     int             `json:"max_attempts"`
	NotBefore       *time.Time      `json:"not_before,omitempty"`
	LeaseNodeID     *int64          `json:"lease_node_id,omitempty"`
	LeaseInstanceID string          `json:"lease_instance_id"`
	LeaseEpoch      int64           `json:"lease_epoch"`
	LeaseExpiresAt  *time.Time      `json:"lease_expires_at,omitempty"`
	HeartbeatAt     *time.Time      `json:"heartbeat_at,omitempty"`
	ResultSummary   json.RawMessage `json:"result_summary"`
	Error           string          `json:"error"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
}

// Accepts reports whether a result batch belongs to this work item's current
// lease. It is the cheap in-process check; the durable write must still lock
// the work-item row and repeat the comparison in the same transaction.
func (w WorkItem) Accepts(batch ScanResultBatch) error {
	if batch.WorkItemID != w.ID {
		return ErrWorkItemMismatch
	}
	if batch.LeaseEpoch != w.LeaseEpoch || batch.NodeInstanceID != w.LeaseInstanceID {
		return ErrStaleLease
	}
	return nil
}

// Node is a scan execution node. TokenHash is never serialized.
type Node struct {
	ID             int64           `json:"id"`
	Name           string          `json:"name"`
	Kind           string          `json:"kind"`
	ManagedBy      string          `json:"managed_by"`
	Deletable      bool            `json:"deletable"`
	DesiredState   string          `json:"desired_state"`
	Status         string          `json:"status"`
	InstanceID     string          `json:"instance_id"`
	Priority       int             `json:"priority"`
	TokenHash      string          `json:"-"`
	TokenRevokedAt *time.Time      `json:"token_revoked_at,omitempty"`
	Capabilities   json.RawMessage `json:"capabilities"`
	MaxConcurrency int             `json:"max_concurrency"`
	Labels         json.RawMessage `json:"labels"`
	Version        string          `json:"version"`
	// ControlPlaneURL is the endpoint the node is currently using. It is
	// reported in every heartbeat so the panel can show whether an endpoint
	// migration is still pending.
	ControlPlaneURL string     `json:"control_plane_url,omitempty"`
	RegisteredAt    time.Time  `json:"registered_at"`
	LastHeartbeat   *time.Time `json:"last_heartbeat,omitempty"`
	LastError       string     `json:"last_error"`
	LastErrorAt     *time.Time `json:"last_error_at,omitempty"`
	DisabledAt      *time.Time `json:"disabled_at,omitempty"`
	DrainedAt       *time.Time `json:"drained_at,omitempty"`
	DeletedAt       *time.Time `json:"deleted_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	// Health and LastCommand are computed by the HTTP layer from the last
	// heartbeat and the command queue. They are not stored columns.
	Health      *NodeHealth   `json:"health,omitempty"`
	LastCommand *NodeCommand  `json:"last_command,omitempty"`
	Workload    *NodeWorkload `json:"workload,omitempty"`
}

// NodeWorkload is the node's active lease load, computed from scan_work_items.
type NodeWorkload struct {
	ActiveWorkItems int `json:"active_work_items"`
	Running         int `json:"running"`
	Leased          int `json:"leased"`
	ActiveJobs      int `json:"active_jobs"`
}

// NodeEvent is append-only node lifecycle history.
type NodeEvent struct {
	ID        int64           `json:"id"`
	NodeID    int64           `json:"node_id"`
	Event     string          `json:"event"`
	Reason    string          `json:"reason"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt time.Time       `json:"created_at"`
}

// RegistrationToken is a short-lived, single-use enrollment token. Only its
// hash is stored and TokenHash is never serialized.
type RegistrationToken struct {
	ID        int64           `json:"id"`
	TokenHash string          `json:"-"`
	NameHint  string          `json:"name_hint"`
	Labels    json.RawMessage `json:"labels"`
	MaxUses   int             `json:"max_uses"`
	UsedCount int             `json:"used_count"`
	ExpiresAt time.Time       `json:"expires_at"`
	RevokedAt *time.Time      `json:"revoked_at,omitempty"`
	CreatedBy *int64          `json:"created_by,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
}

// EnginePack pins an engine image by digest and its typed I/O contract.
type EnginePack struct {
	ID           int64           `json:"id"`
	Engine       string          `json:"engine"`
	Version      string          `json:"version"`
	Image        string          `json:"image"`
	ImageDigest  string          `json:"image_digest"`
	InputSchema  json.RawMessage `json:"input_schema"`
	OutputSchema json.RawMessage `json:"output_schema"`
	Enabled      bool            `json:"enabled"`
	CreatedAt    time.Time       `json:"created_at"`
}

// Run snapshots the node instance, lease epoch and egress of one engine run.
type Run struct {
	ID             int64           `json:"id"`
	WorkItemID     int64           `json:"work_item_id"`
	NodeID         *int64          `json:"node_id,omitempty"`
	NodeInstanceID string          `json:"node_instance_id"`
	LeaseEpoch     int64           `json:"lease_epoch"`
	EgressLabel    string          `json:"egress_label"`
	Engine         string          `json:"engine"`
	EngineVersion  string          `json:"engine_version"`
	ImageDigest    string          `json:"image_digest"`
	Status         string          `json:"status"`
	ExitCode       *int            `json:"exit_code,omitempty"`
	StartedAt      time.Time       `json:"started_at"`
	FinishedAt     *time.Time      `json:"finished_at,omitempty"`
	LostAt         *time.Time      `json:"lost_at,omitempty"`
	Stats          json.RawMessage `json:"stats"`
	ArtifactURI    string          `json:"artifact_uri"`
	Error          string          `json:"error"`
}

// ScanObservation is one normalized observation. It is history; assets remain
// the current-state table.
type ScanObservation struct {
	Kind       string          `json:"kind"`
	AssetKey   string          `json:"asset_key"`
	ObservedAt time.Time       `json:"observed_at"`
	Data       json.RawMessage `json:"data"`
	RecordHash string          `json:"record_hash"`
	// MatchContext carries bounded HTTP response evidence used only while
	// ingesting this observation. It is never written to observation history.
	MatchContext *ObservationMatchContext `json:"match_context,omitempty"`
}

// ObservationMatchContext is transient fingerprint-matching input. Headers and
// the bounded raw response body can be large and may contain secrets, so the
// node sends them separately from Data and the server discards them after
// matching.
type ObservationMatchContext struct {
	URL                 string              `json:"url,omitempty"`
	ResponseHeaders     map[string][]string `json:"response_headers,omitempty"`
	ResponseBodyPreview string              `json:"response_body_preview,omitempty"`
}

// Observation is a shorter alias for ScanObservation.
type Observation = ScanObservation

// ScanResultBatch is the typed result upload for one work item. The lease
// fields fence out late results from a superseded node instance.
type ScanResultBatch struct {
	WorkItemID     int64             `json:"work_item_id"`
	LeaseEpoch     int64             `json:"lease_epoch"`
	NodeInstanceID string            `json:"node_instance_id"`
	Engine         string            `json:"engine"`
	EngineVersion  string            `json:"engine_version,omitempty"`
	Status         string            `json:"status"`
	ExitCode       *int              `json:"exit_code,omitempty"`
	Error          string            `json:"error,omitempty"`
	Observations   []ScanObservation `json:"observations"`
	// Partial marks an intermediate upload chunk of a large result. The server
	// ingests its observations but keeps the work item leased and running; only
	// a batch without Partial finalizes the run and advances the job. Old nodes
	// omit the field, which preserves the original single-shot behavior.
	Partial bool `json:"partial,omitempty"`
}

// ResultBatch is a shorter alias for ScanResultBatch.
type ResultBatch = ScanResultBatch

// Validate checks the parts a result upload can verify without the database.
// The server must still verify the lease against the locked work-item row.
func (b ScanResultBatch) Validate() error {
	if b.WorkItemID <= 0 {
		return errors.New("work_item_id must be positive")
	}
	if b.LeaseEpoch <= 0 {
		return errors.New("lease_epoch must be positive")
	}
	if strings.TrimSpace(b.NodeInstanceID) == "" {
		return errors.New("node_instance_id is required")
	}
	if strings.TrimSpace(b.Engine) == "" {
		return errors.New("engine is required")
	}
	if b.Status != "" && !ValidRunStatus(b.Status) {
		return fmt.Errorf("invalid result status %q", b.Status)
	}
	for i, observation := range b.Observations {
		if strings.TrimSpace(observation.Kind) == "" {
			return fmt.Errorf("observations[%d].kind is required", i)
		}
		if strings.TrimSpace(observation.AssetKey) == "" {
			return fmt.Errorf("observations[%d].asset_key is required", i)
		}
		if observation.ObservedAt.IsZero() {
			return fmt.Errorf("observations[%d].observed_at is required", i)
		}
		if strings.TrimSpace(observation.RecordHash) == "" {
			return fmt.Errorf("observations[%d].record_hash is required", i)
		}
		if len(observation.Data) > 0 && !json.Valid(observation.Data) {
			return fmt.Errorf("observations[%d].data is not valid JSON", i)
		}
	}
	return nil
}

// Candidate is a scanner hint awaiting triage. It becomes a finding only after
// the evidence workflow confirms it.
type Candidate struct {
	ID             int64           `json:"id"`
	JobID          int64           `json:"job_id"`
	RunID          int64           `json:"run_id"`
	ObservationID  *int64          `json:"observation_id,omitempty"`
	FindingID      *int64          `json:"finding_id,omitempty"`
	Engine         string          `json:"engine"`
	Severity       string          `json:"severity"`
	Title          string          `json:"title"`
	AssetKey       string          `json:"asset_key"`
	Category       string          `json:"category"`
	State          string          `json:"state"`
	Data           json.RawMessage `json:"data"`
	Fingerprint    string          `json:"fingerprint,omitempty"`
	DuplicateOf    *int64          `json:"duplicate_of,omitempty"`
	CanonicalJobID *int64          `json:"canonical_job_id,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
}

// Candidate categories share one triage flow but answer different questions:
// a takeover is a dangling CNAME, a secret is exposure rather than a
// vulnerability, and exposure covers misconfigured artefacts.
const (
	CandidateCategoryVulnerability = "vulnerability"
	CandidateCategoryTakeover      = "takeover"
	CandidateCategorySecret        = "secret"
	CandidateCategoryExposure      = "exposure"
)

// ValidCandidateCategory reports whether v is a known candidate category.
func ValidCandidateCategory(v string) bool {
	switch v {
	case CandidateCategoryVulnerability, CandidateCategoryTakeover,
		CandidateCategorySecret, CandidateCategoryExposure:
		return true
	}
	return false
}

// NormalizeCandidateCategory falls back to vulnerability for empty/unknown
// values so older nodes keep working after the category column is added.
func NormalizeCandidateCategory(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if ValidCandidateCategory(v) {
		return v
	}
	return CandidateCategoryVulnerability
}

func ValidJobStatus(v string) bool {
	switch v {
	case JobStatusDraft, JobStatusQueued, JobStatusRunning, JobStatusPaused,
		JobStatusCancelling, JobStatusCancelled, JobStatusCompleted,
		JobStatusPartial, JobStatusFailed:
		return true
	}
	return false
}

// ValidScanAssetPlane reports whether a scan job may target this resource
// plane. Cloud directory sync is not a network scan, so only external and
// intranet targets are accepted by the scan plane.
func ValidScanAssetPlane(v string) bool {
	return v == AssetPlaneExternal || v == AssetPlaneIntranet
}

func ValidStepStatus(v string) bool {
	switch v {
	case StepStatusPending, StepStatusReady, StepStatusRunning,
		StepStatusDone, StepStatusFailed, StepStatusSkipped:
		return true
	}
	return false
}

func ValidWorkItemStatus(v string) bool {
	switch v {
	case WorkItemStatusPending, WorkItemStatusLeased, WorkItemStatusRunning,
		WorkItemStatusSucceeded, WorkItemStatusFailed, WorkItemStatusExpired,
		WorkItemStatusCancelled:
		return true
	}
	return false
}

func ValidOrigin(v string) bool {
	return v == OriginManual || v == OriginSchedule
}

func ValidTargetSource(v string) bool {
	switch v {
	case TargetSourceManual, TargetSourceAssetLibrary, TargetSourceFOFA,
		TargetSourceScopeSentry, TargetSourceAI, TargetSourceRiskMatch:
		return true
	}
	return false
}

func ValidNodePlacement(v string) bool {
	switch v {
	case NodePlacementLocalOnly, NodePlacementLocalFirst,
		NodePlacementAuto, NodePlacementRemoteOptimized, NodePlacementPinned:
		return true
	}
	return false
}

func ValidNodeKind(v string) bool {
	return v == NodeKindLocal || v == NodeKindRemote
}

func ValidNodeDesiredState(v string) bool {
	switch v {
	case NodeDesiredActive, NodeDesiredDraining,
		NodeDesiredMaintenance, NodeDesiredDisabled:
		return true
	}
	return false
}

func ValidNodeStatus(v string) bool {
	switch v {
	case NodeStatusUnknown, NodeStatusOnline, NodeStatusDegraded, NodeStatusOffline:
		return true
	}
	return false
}

func ValidRunStatus(v string) bool {
	switch v {
	case RunStatusRunning, RunStatusSucceeded, RunStatusFailed,
		RunStatusLost, RunStatusCancelled:
		return true
	}
	return false
}

func ValidCandidateState(v string) bool {
	switch v {
	case CandidateStateNew, CandidateStateTriaged, CandidateStateVerifying,
		CandidateStateConfirmed, CandidateStateRejected:
		return true
	}
	return false
}

func ValidScheduleRunState(v string) bool {
	switch v {
	case ScheduleRunFired, ScheduleRunSkippedOverlap,
		ScheduleRunSkippedMissed, ScheduleRunBlockedScope, ScheduleRunFailed,
		ScheduleRunManual:
		return true
	}
	return false
}

// Scope is the typed target definition accepted by jobs and schedules. It is a
// target definition, never a permanent authorization: callers must still check
// it against operator-approved task or company scope and snapshot the resolved
// result on the job.
type Scope struct {
	RootDomains []string `json:"root_domains,omitempty"`
	Subdomains  []string `json:"subdomains,omitempty"`
	IPs         []string `json:"ips,omitempty"`
	CIDRs       []string `json:"cidrs,omitempty"`
	URLs        []string `json:"urls,omitempty"`
	// CompanyAssets expands to the network targets already stored for the
	// job's company. ICPs narrows that expansion to assets whose ICP or app ICP
	// matches. Both fields are resolved and authorization-checked server-side;
	// the snapshot stores the concrete targets as well.
	CompanyAssets bool     `json:"company_assets,omitempty"`
	ICPs          []string `json:"icps,omitempty"`
}

// Empty reports whether the scope has no target.
func (s Scope) Empty() bool {
	return len(s.RootDomains) == 0 && len(s.Subdomains) == 0 &&
		len(s.IPs) == 0 && len(s.CIDRs) == 0 && len(s.URLs) == 0 &&
		!s.CompanyAssets && len(s.ICPs) == 0
}

// ParseScope decodes and validates a JSON scope object.
func ParseScope(raw json.RawMessage) (Scope, error) {
	var s Scope
	if len(raw) == 0 {
		return s, errors.New("scope is required")
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return s, fmt.Errorf("scope: %w", err)
	}
	if err := s.Normalize(); err != nil {
		return s, err
	}
	return s, nil
}

// Normalize trims, lowercases domain targets and rejects malformed values.
func (s *Scope) Normalize() error {
	if s.Empty() {
		return errors.New("scope must contain at least one target")
	}
	var icps []string
	for _, v := range s.ICPs {
		v = strings.ToLower(strings.Join(strings.Fields(v), ""))
		if v == "" {
			continue
		}
		if utf8.RuneCountInString(v) > 200 {
			return fmt.Errorf("invalid icp %q: must be at most 200 characters", v)
		}
		icps = append(icps, v)
	}
	if len(icps) > 20 {
		return errors.New("scope accepts at most 20 ICP values")
	}
	s.ICPs = dedupe(icps)
	var err error
	var rootWildcards []string
	if s.RootDomains, rootWildcards, err = normalizeDomains(s.RootDomains); err != nil {
		return fmt.Errorf("root_domains: %w", err)
	}
	var subWildcards []string
	if s.Subdomains, subWildcards, err = normalizeDomains(s.Subdomains); err != nil {
		return fmt.Errorf("subdomains: %w", err)
	}
	// A wildcard target means "everything below this name". The root-domain
	// lane is the one that already carries that meaning for discovery engines,
	// so fold both root and subdomain wildcards into it.
	s.RootDomains = dedupe(append(s.RootDomains, append(rootWildcards, subWildcards...)...))
	var ips []string
	for _, v := range s.IPs {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if netParseIP(v) == nil {
			return fmt.Errorf("invalid ip %q", v)
		}
		ips = append(ips, v)
	}
	s.IPs = dedupe(ips)
	var cidrs []string
	for _, v := range s.CIDRs {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if !validCIDR(v) {
			return fmt.Errorf("invalid cidr %q", v)
		}
		cidrs = append(cidrs, v)
	}
	s.CIDRs = dedupe(cidrs)
	var urls []string
	for _, v := range s.URLs {
		u, host := ingest.URL(v)
		if u == "" || host == "" {
			return fmt.Errorf("invalid url %q", v)
		}
		urls = append(urls, u)
	}
	s.URLs = dedupe(urls)
	if s.Empty() {
		return errors.New("scope must contain at least one valid target")
	}
	return nil
}

func normalizeDomains(in []string) ([]string, []string, error) {
	var out, wildcardRoots []string
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		v = strings.TrimSuffix(strings.ToLower(v), ".")
		if v == "" {
			continue
		}
		if strings.Contains(v, "*") {
			if !strings.HasPrefix(v, "*.") || strings.Contains(strings.TrimPrefix(v, "*."), "*") {
				return nil, nil, fmt.Errorf("invalid wildcard domain %q (only a leading *. is supported)", v)
			}
			v = strings.TrimPrefix(v, "*.")
			if v == "" {
				return nil, nil, fmt.Errorf("invalid wildcard domain")
			}
			ascii, err := normalizeIDNDomain(v)
			if err != nil {
				return nil, nil, fmt.Errorf("invalid domain %q: %w", v, err)
			}
			wildcardRoots = append(wildcardRoots, ascii)
			continue
		}
		ascii, err := normalizeIDNDomain(v)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid domain %q: %w", v, err)
		}
		out = append(out, ascii)
	}
	return dedupe(out), dedupe(wildcardRoots), nil
}

// normalizeIDNDomain converts a Unicode domain to its lowercase ASCII
// (punycode) form before the existing hostname validator runs. The validator
// stays ASCII-only so an invalid label cannot reach a scanner.
func normalizeIDNDomain(v string) (string, error) {
	ascii, err := idna.Lookup.ToASCII(strings.TrimSpace(v))
	if err != nil {
		return "", err
	}
	ascii = strings.ToLower(strings.TrimSpace(ascii))
	if !validHostname(ascii) {
		return "", fmt.Errorf("invalid hostname")
	}
	return ascii, nil
}

// NormalizeScopeTarget validates one operator-supplied target. It is used by
// connectors (APP-to-network mappings, collection plugins) that add targets
// outside the regular job scope editor but must obey the same syntax rules.
func NormalizeScopeTarget(kind, value string) (string, error) {
	kind = strings.ToLower(strings.TrimSpace(kind))
	value = strings.TrimSpace(value)
	if value == "" {
		return "", errors.New("target value is required")
	}
	switch kind {
	case "root_domain", "domain", "subdomain":
		value = strings.TrimPrefix(strings.ToLower(value), "*.")
		ascii, err := normalizeIDNDomain(value)
		if err != nil {
			return "", err
		}
		return ascii, nil
	case "ip":
		ip := netParseIP(value)
		if ip == nil {
			return "", fmt.Errorf("invalid ip %q", value)
		}
		return ip.String(), nil
	case "cidr":
		_, network, err := net.ParseCIDR(value)
		if err != nil {
			return "", fmt.Errorf("invalid cidr %q", value)
		}
		return network.String(), nil
	case "url":
		u, host := ingest.URL(value)
		if u == "" || host == "" {
			return "", fmt.Errorf("invalid url %q", value)
		}
		return u, nil
	default:
		return "", fmt.Errorf("invalid target type %q", kind)
	}
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// StageDefinition is one structured pipeline stage. It never contains a shell
// command: the node maps (engine, inputs, params) to a typed adapter.
type StageDefinition struct {
	ID        string         `json:"id"`
	Stage     string         `json:"stage"`
	Engine    string         `json:"engine"`
	DependsOn []string       `json:"depends_on,omitempty"`
	Input     string         `json:"input"`
	BatchSize int            `json:"batch_size,omitempty"`
	Params    map[string]any `json:"params,omitempty"`
}

// ProfileDefinition is the JSONB definition stored on scan_profiles.
type ProfileDefinition struct {
	Version int               `json:"version"`
	Stages  []StageDefinition `json:"stages"`
}

// ParseProfileDefinition decodes and validates a profile definition.
func ParseProfileDefinition(raw json.RawMessage) (ProfileDefinition, error) {
	var def ProfileDefinition
	if err := json.Unmarshal(raw, &def); err != nil {
		return def, fmt.Errorf("profile definition: %w", err)
	}
	if err := def.Validate(); err != nil {
		return def, err
	}
	return def, nil
}

// Validate enforces unique ids, known dependencies, allowed input kinds and
// acyclic ordering.
func (d ProfileDefinition) Validate() error {
	if len(d.Stages) == 0 {
		return errors.New("profile must define at least one stage")
	}
	byID := map[string]StageDefinition{}
	for i, st := range d.Stages {
		if strings.TrimSpace(st.ID) == "" {
			return fmt.Errorf("stages[%d].id is required", i)
		}
		if _, ok := byID[st.ID]; ok {
			return fmt.Errorf("duplicate stage id %q", st.ID)
		}
		if strings.TrimSpace(st.Engine) == "" {
			return fmt.Errorf("stage %q: engine is required", st.ID)
		}
		if err := ValidateContentParams(st.Engine, st.Params); err != nil {
			return fmt.Errorf("stage %q: %w", st.ID, err)
		}
		if !ValidStageInput(st.Input) {
			return fmt.Errorf("stage %q: invalid input %q", st.ID, st.Input)
		}
		if st.BatchSize < 0 || st.BatchSize > 10000 {
			return fmt.Errorf("stage %q: batch_size out of range", st.ID)
		}
		byID[st.ID] = st
	}
	for _, st := range d.Stages {
		for _, dep := range st.DependsOn {
			if _, ok := byID[dep]; !ok {
				return fmt.Errorf("stage %q depends on unknown stage %q", st.ID, dep)
			}
			if dep == st.ID {
				return fmt.Errorf("stage %q depends on itself", st.ID)
			}
		}
	}
	// Topological check via DFS colours.
	const (
		white = 0
		grey  = 1
		black = 2
	)
	colour := map[string]int{}
	var visit func(id string) error
	visit = func(id string) error {
		switch colour[id] {
		case grey:
			return fmt.Errorf("profile has a dependency cycle at %q", id)
		case black:
			return nil
		}
		colour[id] = grey
		for _, dep := range byID[id].DependsOn {
			if err := visit(dep); err != nil {
				return err
			}
		}
		colour[id] = black
		return nil
	}
	for id := range byID {
		if err := visit(id); err != nil {
			return err
		}
	}
	return nil
}

// ValidStageInput reports whether an input kind is supported by the planner.
func ValidStageInput(v string) bool {
	switch v {
	case "root_domain", "subdomain", "host", "ip", "cidr", "url", "http_url", "service", "domain":
		return true
	}
	return false
}

// ContentRefs extracts operator-managed content ids from a stage's params.
// Numbers are the canonical form, but numeric strings are accepted so a
// hand-edited params JSON stays forgiving. Ids are deduplicated in order.
func ContentRefs(params map[string]any) (wordlistID int64, templateIDs []int64, err error) {
	if params == nil {
		return 0, nil, nil
	}
	if raw, ok := params[ParamWordlistContentID]; ok && raw != nil {
		id, ok := contentID(raw)
		if !ok || id <= 0 {
			return 0, nil, fmt.Errorf("%s must be a positive integer", ParamWordlistContentID)
		}
		wordlistID = id
	}
	raw, ok := params[ParamTemplateContentIDs]
	if !ok || raw == nil {
		return wordlistID, nil, nil
	}
	seen := map[int64]bool{}
	add := func(value any) error {
		id, ok := contentID(value)
		if !ok || id <= 0 {
			return fmt.Errorf("%s contains a non-positive or non-integer id", ParamTemplateContentIDs)
		}
		if seen[id] {
			return nil
		}
		seen[id] = true
		templateIDs = append(templateIDs, id)
		return nil
	}
	switch v := raw.(type) {
	case []any:
		for _, item := range v {
			if err := add(item); err != nil {
				return 0, nil, err
			}
		}
	case []string:
		for _, item := range v {
			if err := add(item); err != nil {
				return 0, nil, err
			}
		}
	case []int64:
		for _, item := range v {
			if err := add(item); err != nil {
				return 0, nil, err
			}
		}
	case []int:
		for _, item := range v {
			if err := add(item); err != nil {
				return 0, nil, err
			}
		}
	case string:
		for _, part := range strings.Split(v, ",") {
			if strings.TrimSpace(part) == "" {
				continue
			}
			if err := add(part); err != nil {
				return 0, nil, err
			}
		}
	default:
		return 0, nil, fmt.Errorf("%s must be an array of ids", ParamTemplateContentIDs)
	}
	if len(templateIDs) > MaxScanContentTemplatesPerStage {
		return 0, nil, fmt.Errorf("%s may reference at most %d templates",
			ParamTemplateContentIDs, MaxScanContentTemplatesPerStage)
	}
	return wordlistID, templateIDs, nil
}

// ValidateContentParams enforces which engine may consume which content kind.
func ValidateContentParams(engine string, params map[string]any) error {
	wordlistID, templateIDs, err := ContentRefs(params)
	if err != nil {
		return err
	}
	if wordlistID > 0 && engine != "ffuf" && engine != "dnsx" {
		return fmt.Errorf("%s is only supported by ffuf and dnsx stages", ParamWordlistContentID)
	}
	if len(templateIDs) > 0 && engine != "nuclei" {
		return fmt.Errorf("%s is only supported by nuclei stages", ParamTemplateContentIDs)
	}
	if wordlistID > 0 && len(templateIDs) > 0 {
		return errors.New("a stage cannot reference both a wordlist and nuclei templates")
	}
	if raw, ok := params[ParamWordlistProfile]; ok && raw != nil {
		if engine != "ffuf" && engine != "dnsx" {
			return fmt.Errorf("%s is only supported by ffuf and dnsx stages", ParamWordlistProfile)
		}
		profile, ok := raw.(string)
		if !ok {
			return fmt.Errorf("%s must be a string", ParamWordlistProfile)
		}
		switch strings.ToLower(strings.TrimSpace(profile)) {
		case WordlistProfileSmall, WordlistProfileBalanced:
		default:
			return fmt.Errorf("%s must be small or balanced, got %q", ParamWordlistProfile, profile)
		}
	}
	if raw, ok := params["template_ids"]; ok && raw != nil {
		if engine != "nuclei" {
			return errors.New("template_ids is only supported by nuclei stages")
		}
		ids := scalarStringList(raw)
		if ids == nil {
			return errors.New("template_ids must be an array of template ids")
		}
		if len(ids) == 0 || len(ids) > 100 {
			return errors.New("template_ids must contain between 1 and 100 ids")
		}
		for _, id := range ids {
			if len(id) == 0 || len(id) > 128 {
				return errors.New("template_ids contains an invalid template id")
			}
			for _, r := range id {
				if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
					(r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.') {
					return fmt.Errorf("template_ids contains invalid character %q", r)
				}
			}
		}
	}
	return nil
}

func scalarStringList(value any) []string {
	var raw []string
	switch v := value.(type) {
	case string:
		raw = strings.Split(v, ",")
	case []any:
		for _, item := range v {
			text, ok := item.(string)
			if !ok {
				return nil
			}
			raw = append(raw, text)
		}
	case []string:
		raw = v
	default:
		return nil
	}
	out := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, item := range raw {
		item = strings.TrimSpace(item)
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	return out
}

func contentID(value any) (int64, bool) {
	switch v := value.(type) {
	case float64:
		if v <= 0 || v != math.Trunc(v) || v > math.MaxInt64 {
			return 0, false
		}
		return int64(v), true
	case int:
		return int64(v), v > 0
	case int64:
		return v, v > 0
	case json.Number:
		n, err := strconv.ParseInt(string(v), 10, 64)
		return n, err == nil && n > 0
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		return n, err == nil && n > 0
	}
	return 0, false
}

func netParseIP(v string) net.IP { return net.ParseIP(v) }

func validCIDR(v string) bool {
	_, _, err := net.ParseCIDR(v)
	return err == nil
}

func validHostname(v string) bool {
	if len(v) == 0 || len(v) > 253 || net.ParseIP(v) != nil {
		return false
	}
	for _, label := range strings.Split(v, ".") {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		for i, r := range label {
			switch {
			case r >= 'a' && r <= 'z':
			case r >= '0' && r <= '9':
			case r == '-' && i > 0 && i < len(label)-1:
			default:
				return false
			}
		}
	}
	return true
}

// ObservationPayload is the typed body of one scan_observations.data object.
// Asset is normalized through the same insert_assets rules as the legacy
// importer; enrichment fields only attach to the resulting asset.
type ObservationPayload struct {
	Asset            *ingest.Asset     `json:"asset,omitempty"`
	Candidate        *CandidatePayload `json:"candidate,omitempty"`
	WebServer        string            `json:"web_server,omitempty"`
	CDNName          string            `json:"cdn_name,omitempty"`
	EdgeEvidence     *edge.Evidence    `json:"edge_evidence,omitempty"`
	JARM             string            `json:"jarm,omitempty"`
	Tags             []string          `json:"tags,omitempty"`
	TLS              json.RawMessage   `json:"tls,omitempty"`
	ResponseBodyHash string            `json:"response_body_hash,omitempty"`
	FirstSeen        *time.Time        `json:"first_seen,omitempty"`
	Artifacts        []ArtifactRef     `json:"artifacts,omitempty"`
	// ScreenshotArtifactID references the screenshot uploaded for this
	// observation's asset. Zero means no screenshot.
	ScreenshotArtifactID int64 `json:"screenshot_artifact_id,omitempty"`
}

// CandidatePayload is a scanner hint. It must not be written as a finding.
type CandidatePayload struct {
	TemplateID string          `json:"template_id,omitempty"`
	Severity   string          `json:"severity,omitempty"`
	Title      string          `json:"title,omitempty"`
	Category   string          `json:"category,omitempty"`
	Data       json.RawMessage `json:"data,omitempty"`
}

// ArtifactRef points at a stored artifact; the database stores metadata only.
type ArtifactRef struct {
	Kind        string `json:"kind"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type,omitempty"`
	SizeBytes   int64  `json:"size_bytes,omitempty"`
	SHA256      string `json:"sha256,omitempty"`
	StoragePath string `json:"storage_path,omitempty"`
}

// Artifact is a stored artifact row.
type Artifact struct {
	ID          int64     `json:"id"`
	JobID       int64     `json:"job_id"`
	RunID       int64     `json:"run_id"`
	WorkItemID  int64     `json:"work_item_id"`
	Kind        string    `json:"kind"`
	Filename    string    `json:"filename"`
	ContentType string    `json:"content_type"`
	SizeBytes   int64     `json:"size_bytes"`
	SHA256      string    `json:"sha256"`
	StoragePath string    `json:"-"`
	CreatedAt   time.Time `json:"created_at"`
}

// NodeRegisterRequest enrolls a remote node with a one-time registration token.
type NodeRegisterRequest struct {
	Name         string          `json:"name"`
	InstanceID   string          `json:"instance_id"`
	Version      string          `json:"version"`
	Capabilities json.RawMessage `json:"capabilities"`
}

// NodeHeartbeatRequest reports liveness and capabilities.
type NodeHeartbeatRequest struct {
	InstanceID      string          `json:"instance_id"`
	Status          string          `json:"status"`
	Version         string          `json:"version"`
	ControlPlaneURL string          `json:"control_plane_url,omitempty"`
	Capabilities    json.RawMessage `json:"capabilities"`
	LastError       string          `json:"last_error,omitempty"`
}

// WorkClaim is one leased work item plus the engine metadata the node needs.
type WorkClaim struct {
	WorkItem      WorkItem    `json:"work_item"`
	Job           Job         `json:"job"`
	Step          Step        `json:"step"`
	EnginePack    *EnginePack `json:"engine_pack,omitempty"`
	EgressLabel   string      `json:"egress_label"`
	EgressExpires time.Time   `json:"egress_expires_at"`
	// PartialResults tells the node this control plane understands
	// ScanResultBatch.Partial and can accept chunked uploads. Older control
	// planes omit it and treat every result POST as final, so the node falls
	// back to one batch instead of losing everything after the first chunk.
	PartialResults bool `json:"partial_results,omitempty"`
}

// DirectEgressLabel marks a claim that runs without an egress proxy.
const DirectEgressLabel = "direct"

// NodeEgressLabel returns the normalized egress label declared on a node's
// labels object. Nodes without an "egress" label run with direct egress.
func NodeEgressLabel(labels json.RawMessage) string {
	if len(labels) == 0 {
		return DirectEgressLabel
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(labels, &fields); err != nil {
		return DirectEgressLabel
	}
	raw, ok := fields["egress"]
	if !ok {
		return DirectEgressLabel
	}
	var label string
	if err := json.Unmarshal(raw, &label); err != nil {
		return DirectEgressLabel
	}
	label = strings.ToLower(strings.TrimSpace(label))
	if label == "" || len(label) > 64 {
		return DirectEgressLabel
	}
	for _, r := range label {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			continue
		}
		return DirectEgressLabel
	}
	return label
}
