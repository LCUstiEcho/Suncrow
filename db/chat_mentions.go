package db

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const (
	MentionContentVersion         = 2
	MentionSearchSchemaVersion    = 2
	MentionSnapshotSchemaVersion  = 1
	DefaultMentionLimit           = 20
	MaxMentionLimit               = 50
	MaxMentionQueryRunes          = 200
	MaxUniqueMentions             = 10
	MaxMessageParts               = 400
	MaxMessageTextRunes           = 256_000
	MaxMentionSnapshotPayloadSize = 32 << 10
)

const (
	EntityKindAsset   = "asset"
	EntityKindFinding = "finding"
	EntityKindCompany = "company"
)

const (
	EntryKindChat         = "chat"
	EntryKindDraftChat    = "draft_chat"
	EntryKindTaskChat     = "task_chat"
	EntryKindWorker       = "worker"
	EntryKindSideQuestion = "side_question"
	EntryKindBridge       = "bridge"
)

const (
	PipelineAgent        = "agent"
	PipelineWorker       = "worker"
	PipelineSideQuestion = "side_question"
	PipelineTaskAgent    = "task_agent"
)

const (
	MentionLifecycleActive   = "active"
	MentionLifecycleMerged   = "merged"
	MentionLifecycleDeleted  = "deleted"
	MentionLifecycleRedacted = "redacted"
)

const (
	MentionFreshnessFresh   = "fresh"
	MentionFreshnessStale   = "stale"
	MentionFreshnessUnknown = "unknown"
)

const (
	MentionResolutionResolved      = "resolved"
	MentionResolutionMergedNotice  = "merged_notice"
	MentionResolutionUpdatedNotice = "updated_notice"
)

// MessagePart is one item in the versioned message document. New messages only
// use text and mention. Label/LegacyUntracked exist so migrated messages can be
// displayed without guessing a current resource identity.
type MessagePart struct {
	Type            string `json:"type"`
	Text            string `json:"text,omitempty"`
	MentionID       string `json:"mention_id,omitempty"`
	Label           string `json:"label,omitempty"`
	LegacyUntracked bool   `json:"legacy_untracked,omitempty"`
}

// SourceRef identifies a permanent resource reference. LegacyKind/LegacyID are
// accepted only at compatibility entry points and are converted to a permanent
// resource_ref_id before a message is committed.
type SourceRef struct {
	EntityKind    string `json:"entity_kind"`
	ResourceRefID int64  `json:"resource_ref_id,omitempty"`
	LegacyKind    string `json:"legacy_kind,omitempty"`
	LegacyID      int64  `json:"legacy_id,omitempty"`
}

type MentionSelection struct {
	MentionID    string    `json:"mention_id"`
	SourceRef    SourceRef `json:"source_ref"`
	SelectedHash string    `json:"selected_hash,omitempty"`
}

type MessageAttachment struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	UploadID string `json:"upload_id,omitempty"`
}

type MessageContent struct {
	ContentVersion int                 `json:"content_version"`
	Parts          []MessagePart       `json:"parts"`
	Mentions       []MentionSelection  `json:"mentions"`
	Attachments    []MessageAttachment `json:"attachments,omitempty"`
}

type MentionOwnerScope struct {
	Kind      string `json:"kind"`
	Label     string `json:"label,omitempty"`
	CompanyID int64  `json:"company_id,omitempty"`
}

type MentionDisplay struct {
	KindLabelKey string `json:"kind_label_key"`
	TypeLabelKey string `json:"type_label_key,omitempty"`
	Label        string `json:"label"`
	Description  string `json:"description,omitempty"`
}

type MentionBadge struct {
	Code string `json:"code"`
}

type MentionPreview struct {
	SourceRef   SourceRef          `json:"source_ref"`
	Display     MentionDisplay     `json:"display"`
	Facets      map[string]any     `json:"facets"`
	OwnerScope  *MentionOwnerScope `json:"owner_scope,omitempty"`
	Lifecycle   string             `json:"lifecycle"`
	Freshness   string             `json:"freshness"`
	Badges      []MentionBadge     `json:"badges"`
	PreviewHash string             `json:"preview_hash"`
}

type MentionSearchResult struct {
	SchemaVersion      int              `json:"schema_version"`
	Limit              int              `json:"limit"`
	HasMore            bool             `json:"has_more"`
	Items              []MentionPreview `json:"items"`
	AuthorizationScope string           `json:"authorization_scope"`
}

type MentionFilterOption struct {
	Value    string `json:"value"`
	LabelKey string `json:"label_key"`
}

type MentionFilterDescriptor struct {
	Key      string                `json:"key"`
	LabelKey string                `json:"label_key"`
	Options  []MentionFilterOption `json:"options,omitempty"`
}

type MentionKindDescriptor struct {
	EntityKind      string                    `json:"entity_kind"`
	LabelKey        string                    `json:"label_key"`
	IconKey         string                    `json:"icon_key"`
	AllowedContexts []string                  `json:"allowed_contexts"`
	Filters         []MentionFilterDescriptor `json:"filters"`
}

type MentionCatalog struct {
	SchemaVersion int                     `json:"schema_version"`
	Kinds         []MentionKindDescriptor `json:"kinds"`
}

func MentionCatalogDescriptors() MentionCatalog {
	contexts := []string{"chat", "draft_chat", "task_chat", "worker", "side_question"}
	return MentionCatalog{
		SchemaVersion: MentionSearchSchemaVersion,
		Kinds: []MentionKindDescriptor{
			{
				EntityKind:      EntityKindAsset,
				LabelKey:        "mention.kind.asset",
				IconKey:         "layers",
				AllowedContexts: contexts,
				Filters: []MentionFilterDescriptor{
					{
						Key:      "plane",
						LabelKey: "mention.filter.asset.plane",
						Options: []MentionFilterOption{
							{Value: AssetPlaneExternal, LabelKey: "mention.asset.plane.external"},
							{Value: AssetPlaneIntranet, LabelKey: "mention.asset.plane.intranet"},
							{Value: AssetPlaneCloud, LabelKey: "mention.asset.plane.cloud"},
						},
					},
					{
						Key:      "asset_kind",
						LabelKey: "mention.filter.asset.kind",
						Options: []MentionFilterOption{
							{Value: "endpoint", LabelKey: "mention.asset.kind.endpoint"},
							{Value: "ip", LabelKey: "mention.asset.kind.ip"},
							{Value: "app", LabelKey: "mention.asset.kind.app"},
							{Value: "root_domain", LabelKey: "mention.asset.kind.root_domain"},
							{Value: "subdomain", LabelKey: "mention.asset.kind.subdomain"},
							{Value: "service", LabelKey: "mention.asset.kind.service"},
							{Value: "host", LabelKey: "mention.asset.kind.host"},
							{Value: "identity", LabelKey: "mention.asset.kind.identity"},
							{Value: "ad_domain", LabelKey: "mention.asset.kind.ad_domain"},
							{Value: "ad_forest", LabelKey: "mention.asset.kind.ad_forest"},
							{Value: "aad_tenant", LabelKey: "mention.asset.kind.aad_tenant"},
							{Value: "identity_principal", LabelKey: "mention.asset.kind.identity_principal"},
							{Value: "app_sp", LabelKey: "mention.asset.kind.app_sp"},
							{Value: "device", LabelKey: "mention.asset.kind.device"},
						},
					},
				},
			},
			{
				EntityKind:      EntityKindFinding,
				LabelKey:        "mention.kind.finding",
				IconKey:         "shield-alert",
				AllowedContexts: contexts,
				Filters: []MentionFilterDescriptor{
					{Key: "severity", LabelKey: "mention.filter.finding.severity"},
					{Key: "status", LabelKey: "mention.filter.finding.status"},
				},
			},
			{
				EntityKind:      EntityKindCompany,
				LabelKey:        "mention.kind.company",
				IconKey:         "building-2",
				AllowedContexts: contexts,
				Filters:         []MentionFilterDescriptor{},
			},
		},
	}
}

// MentionInputError is a stable, client-actionable failure. Callers map Code to
// HTTP status and never expose wrapped SQL or Go errors.
type MentionInputError struct {
	Code       string
	MessageKey string
	Details    []MentionInputProblem
}

type MentionInputProblem struct {
	MentionID string `json:"mention_id,omitempty"`
	Reason    string `json:"reason"`
}

func (e *MentionInputError) Error() string { return e.Code }

func mentionError(code, messageKey string, details ...MentionInputProblem) *MentionInputError {
	return &MentionInputError{Code: code, MessageKey: messageKey, Details: details}
}

var ErrIdempotencyConflict = mentionError("idempotency_conflict", "mention.error.idempotency_conflict")

var (
	mentionIDPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	legacyMentionRE  = regexp.MustCompile(`@\[(finding|asset|company|endpoint|IP|app|domain|subdomain|service)#([0-9]+)(?: [^\]\r\n]*)?\]`)
)

var legacyAssetKind = map[string]string{
	"endpoint":  "endpoint",
	"IP":        "ip",
	"app":       "app",
	"domain":    "root_domain",
	"subdomain": "subdomain",
	"service":   "service",
}

// ParseLegacyMessage converts the previous first-party token syntax into the
// versioned document exactly once. It never consults current resource tables.
func ParseLegacyMessage(text string) MessageContent {
	content := MessageContent{
		ContentVersion: MentionContentVersion,
		Parts:          make([]MessagePart, 0, 4),
		Mentions:       make([]MentionSelection, 0),
	}
	matches := legacyMentionRE.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		if text != "" {
			content.Parts = append(content.Parts, MessagePart{Type: "text", Text: text})
		}
		return content
	}
	bySource := map[string]string{}
	cursor := 0
	nextID := 1
	for _, loc := range matches {
		if loc[0] > cursor {
			content.Parts = append(content.Parts, MessagePart{Type: "text", Text: text[cursor:loc[0]]})
		}
		rawKind := text[loc[2]:loc[3]]
		rawID := text[loc[4]:loc[5]]
		var id int64
		for _, r := range rawID {
			id = id*10 + int64(r-'0')
			if id > (1<<63-1)/10 {
				id = 0
				break
			}
		}
		if id <= 0 {
			content.Parts = append(content.Parts, MessagePart{Type: "text", Text: text[loc[0]:loc[1]]})
			cursor = loc[1]
			continue
		}
		entityKind := EntityKindAsset
		compatKind := rawKind
		switch rawKind {
		case "finding":
			entityKind, compatKind = EntityKindFinding, ""
		case "company":
			entityKind, compatKind = EntityKindCompany, ""
		default:
			compatKind = legacyAssetKind[rawKind]
		}
		sourceKey := fmt.Sprintf("%s:%s:%d", entityKind, compatKind, id)
		mentionID := bySource[sourceKey]
		if mentionID == "" {
			mentionID = fmt.Sprintf("m%d", nextID)
			nextID++
			bySource[sourceKey] = mentionID
			content.Mentions = append(content.Mentions, MentionSelection{
				MentionID: mentionID,
				SourceRef: SourceRef{
					EntityKind: entityKind,
					LegacyKind: compatKind,
					LegacyID:   id,
				},
			})
		}
		content.Parts = append(content.Parts, MessagePart{Type: "mention", MentionID: mentionID})
		cursor = loc[1]
	}
	if cursor < len(text) {
		content.Parts = append(content.Parts, MessagePart{Type: "text", Text: text[cursor:]})
	}
	return content
}

func PlainMessageContent(text string, attachments []MessageAttachment) MessageContent {
	parts := make([]MessagePart, 0, 1)
	if text != "" {
		parts = append(parts, MessagePart{Type: "text", Text: text})
	}
	return MessageContent{
		ContentVersion: MentionContentVersion,
		Parts:          parts,
		Mentions:       []MentionSelection{},
		Attachments:    append([]MessageAttachment(nil), attachments...),
	}
}

// NormalizeMessageContent validates and returns a canonical copy. It merges
// adjacent text parts, drops empty text parts, and orders mention selections by
// mention_id for deterministic hashing. Parts keep their authored order.
func NormalizeMessageContent(in MessageContent, allowLegacyRefs bool) (MessageContent, error) {
	if in.ContentVersion != MentionContentVersion {
		return MessageContent{}, mentionError("invalid_content", "mention.error.invalid_content")
	}
	if len(in.Parts) > MaxMessageParts {
		return MessageContent{}, mentionError("invalid_content", "mention.error.too_many_parts")
	}
	out := MessageContent{
		ContentVersion: MentionContentVersion,
		Parts:          make([]MessagePart, 0, len(in.Parts)),
		Mentions:       make([]MentionSelection, 0, len(in.Mentions)),
		Attachments:    append([]MessageAttachment(nil), in.Attachments...),
	}
	totalRunes := 0
	for _, part := range in.Parts {
		switch part.Type {
		case "text":
			if part.MentionID != "" || part.LegacyUntracked || part.Label != "" {
				return MessageContent{}, mentionError("invalid_content", "mention.error.invalid_part")
			}
			if part.Text == "" {
				continue
			}
			totalRunes += utf8.RuneCountInString(part.Text)
			if totalRunes > MaxMessageTextRunes {
				return MessageContent{}, mentionError("invalid_content", "mention.error.message_too_large")
			}
			if n := len(out.Parts); n > 0 && out.Parts[n-1].Type == "text" {
				out.Parts[n-1].Text += part.Text
			} else {
				out.Parts = append(out.Parts, MessagePart{Type: "text", Text: part.Text})
			}
		case "mention":
			if part.Text != "" || part.Label != "" || part.LegacyUntracked {
				return MessageContent{}, mentionError("invalid_content", "mention.error.invalid_part")
			}
			if !mentionIDPattern.MatchString(part.MentionID) {
				return MessageContent{}, mentionError("invalid_content", "mention.error.invalid_mention_id")
			}
			out.Parts = append(out.Parts, MessagePart{Type: "mention", MentionID: part.MentionID})
		default:
			return MessageContent{}, mentionError("invalid_content", "mention.error.invalid_part")
		}
	}
	if len(in.Mentions) > MaxUniqueMentions {
		return MessageContent{}, mentionError("mention_limit_exceeded", "mention.error.limit")
	}
	seen := make(map[string]struct{}, len(in.Mentions))
	partMentions := map[string]int{}
	for _, part := range out.Parts {
		if part.Type == "mention" {
			partMentions[part.MentionID]++
		}
	}
	for _, mention := range in.Mentions {
		if !mentionIDPattern.MatchString(mention.MentionID) {
			return MessageContent{}, mentionError("invalid_content", "mention.error.invalid_mention_id")
		}
		if _, duplicate := seen[mention.MentionID]; duplicate {
			return MessageContent{}, mentionError("invalid_content", "mention.error.duplicate_mention", MentionInputProblem{MentionID: mention.MentionID, Reason: "duplicate"})
		}
		seen[mention.MentionID] = struct{}{}
		if partMentions[mention.MentionID] == 0 {
			return MessageContent{}, mentionError("invalid_content", "mention.error.unused_mention", MentionInputProblem{MentionID: mention.MentionID, Reason: "unused"})
		}
		ref, err := normalizeSourceRef(mention.SourceRef, allowLegacyRefs)
		if err != nil {
			return MessageContent{}, mentionError("invalid_content", "mention.error.invalid_source_ref", MentionInputProblem{MentionID: mention.MentionID, Reason: "invalid_source_ref"})
		}
		selected := strings.TrimSpace(mention.SelectedHash)
		if selected != "" && !strings.HasPrefix(selected, "sha256:") {
			return MessageContent{}, mentionError("invalid_content", "mention.error.invalid_selected_hash", MentionInputProblem{MentionID: mention.MentionID, Reason: "invalid_selected_hash"})
		}
		out.Mentions = append(out.Mentions, MentionSelection{MentionID: mention.MentionID, SourceRef: ref, SelectedHash: selected})
	}
	for id := range partMentions {
		if _, ok := seen[id]; !ok {
			return MessageContent{}, mentionError("invalid_content", "mention.error.unknown_mention", MentionInputProblem{MentionID: id, Reason: "unknown"})
		}
	}
	if len(out.Mentions) > MaxUniqueMentions {
		return MessageContent{}, mentionError("mention_limit_exceeded", "mention.error.limit")
	}
	sort.Slice(out.Mentions, func(i, j int) bool { return out.Mentions[i].MentionID < out.Mentions[j].MentionID })
	for i := range out.Attachments {
		a := &out.Attachments[i]
		a.Name = strings.TrimSpace(a.Name)
		a.Path = strings.TrimSpace(a.Path)
		a.UploadID = strings.TrimSpace(a.UploadID)
		if a.Name == "" || a.Path == "" || a.Size < 0 || filepath.IsAbs(a.Path) {
			return MessageContent{}, mentionError("invalid_content", "mention.error.invalid_attachment")
		}
		clean := filepath.ToSlash(filepath.Clean(a.Path))
		if clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, "\x00") {
			return MessageContent{}, mentionError("invalid_content", "mention.error.invalid_attachment")
		}
		a.Path = clean
	}
	if len(out.Parts) == 0 && len(out.Attachments) == 0 {
		return MessageContent{}, mentionError("invalid_content", "mention.error.empty")
	}
	return out, nil
}

func normalizeSourceRef(ref SourceRef, allowLegacy bool) (SourceRef, error) {
	switch ref.EntityKind {
	case EntityKindAsset, EntityKindFinding, EntityKindCompany:
	default:
		return SourceRef{}, errors.New("unsupported entity kind")
	}
	if ref.ResourceRefID > 0 && (ref.LegacyID > 0 || ref.LegacyKind != "") {
		return SourceRef{}, errors.New("ambiguous source ref")
	}
	if ref.ResourceRefID > 0 {
		return SourceRef{EntityKind: ref.EntityKind, ResourceRefID: ref.ResourceRefID}, nil
	}
	if !allowLegacy || ref.LegacyID <= 0 {
		return SourceRef{}, errors.New("missing resource ref")
	}
	kind := strings.TrimSpace(ref.LegacyKind)
	switch ref.EntityKind {
	case EntityKindFinding, EntityKindCompany:
		if kind != "" && kind != ref.EntityKind {
			return SourceRef{}, errors.New("legacy kind mismatch")
		}
	case EntityKindAsset:
		if kind != "" && kind != "asset" {
			if _, ok := legacyAssetKind[kind]; !ok {
				return SourceRef{}, errors.New("unsupported legacy asset kind")
			}
		}
	}
	return SourceRef{EntityKind: ref.EntityKind, LegacyKind: kind, LegacyID: ref.LegacyID}, nil
}

func MentionCanonicalRef(entityKind string, resourceRefID int64) SourceRef {
	return SourceRef{EntityKind: entityKind, ResourceRefID: resourceRefID}
}

// MessagePayloadHash covers every semantic input that can change the committed
// message or its immutable snapshots. Client-side display caches are excluded.
func MessagePayloadHash(entryKind, scopeID string, content MessageContent) string {
	type hashMention struct {
		MentionID    string    `json:"mention_id"`
		SourceRef    SourceRef `json:"source_ref"`
		SelectedHash string    `json:"selected_hash,omitempty"`
	}
	type payload struct {
		Version     int                 `json:"version"`
		EntryKind   string              `json:"entry_kind"`
		ScopeID     string              `json:"scope_id"`
		Parts       []MessagePart       `json:"parts"`
		Mentions    []hashMention       `json:"mentions"`
		Attachments []MessageAttachment `json:"attachments"`
	}
	mentions := append([]MentionSelection(nil), content.Mentions...)
	sort.Slice(mentions, func(i, j int) bool { return mentions[i].MentionID < mentions[j].MentionID })
	hm := make([]hashMention, 0, len(mentions))
	for _, m := range mentions {
		hm = append(hm, hashMention{MentionID: m.MentionID, SourceRef: m.SourceRef, SelectedHash: m.SelectedHash})
	}
	b, _ := json.Marshal(payload{
		Version:     MentionContentVersion,
		EntryKind:   entryKind,
		ScopeID:     scopeID,
		Parts:       content.Parts,
		Mentions:    hm,
		Attachments: content.Attachments,
	})
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func NormalizeMentionQuery(raw string) string {
	return norm.NFC.String(strings.TrimSpace(raw))
}

// TruncateGraphemes is a conservative grapheme-aware truncation used for
// display labels and snapshot text. It never splits combining marks, emoji ZWJ
// sequences, variation selectors, skin-tone modifiers, or regional indicators.
func TruncateGraphemes(value string, max int) (string, bool) {
	if max <= 0 {
		return "", value != ""
	}
	runes := []rune(value)
	if len(runes) <= max {
		return value, false
	}
	clusters := graphemeBoundaries(runes)
	if len(clusters) <= max {
		return value, false
	}
	cut := clusters[max]
	return string(runes[:cut]), true
}

func graphemeBoundaries(runes []rune) []int {
	if len(runes) == 0 {
		return nil
	}
	out := []int{0}
	regions := 0
	for i := 1; i < len(runes); i++ {
		r, p := runes[i], runes[i-1]
		join := false
		switch {
		case r == 0x200d || p == 0x200d:
			join = true
		case r == 0xfe0e || r == 0xfe0f || (r >= 0xe0100 && r <= 0xe01ef):
			join = true
		case r >= 0x1f3fb && r <= 0x1f3ff:
			join = true
		case unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || r == 0x200c:
			join = true
		}
		if isRegionalIndicator(p) {
			regions++
		} else {
			regions = 0
		}
		if isRegionalIndicator(r) && isRegionalIndicator(p) && regions%2 == 1 {
			join = true
		}
		if !join {
			out = append(out, i)
		}
	}
	out = append(out, len(runes))
	return out
}

func isRegionalIndicator(r rune) bool { return r >= 0x1f1e6 && r <= 0x1f1ff }

func TruncateRunes(value string, max int) (string, bool) {
	value = norm.NFC.String(value)
	if max <= 0 {
		return "", value != ""
	}
	if utf8.RuneCountInString(value) <= max {
		return value, false
	}
	r := []rune(value)
	return string(r[:max]), true
}
