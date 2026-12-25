package db

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// CompanyScopePreviewRule is one parsed rule in a dry-run preview of an
// agent-proposed company scope write.
type CompanyScopePreviewRule struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
	Raw   string `json:"raw,omitempty"`
}

// CompanyScopeWritePreview is the read-only impact report of a prospective
// global company scope write (add_company_scope). It is computed without
// writing anything so an operator can approve the exact change.
type CompanyScopeWritePreview struct {
	CompanyID            int64                     `json:"company_id,omitempty"`
	CompanyName          string                    `json:"company_name"`
	CompanyExists        bool                      `json:"company_exists"`
	CompanyWillBeCreated bool                      `json:"company_will_be_created"`
	NameWillChange       bool                      `json:"name_will_change"`
	PreviousName         string                    `json:"previous_name,omitempty"`
	LogoWillChange       bool                      `json:"logo_will_change"`
	Rules                []CompanyScopePreviewRule `json:"rules"`
	WillAdd              int                       `json:"will_add"`
	WillSkip             int                       `json:"will_skip"`
	Invalid              int                       `json:"invalid"`
	ValidationErrors     []string                  `json:"validation_errors,omitempty"`
	ExistingRules        int                       `json:"existing_rules"`
	AssetsInCompany      int64                     `json:"assets_in_company"`
	// Digest identifies the exact input + current DB state the preview was
	// computed from; a confirm call recomputes it and refuses when it drifted.
	Digest string `json:"-"`
}

// CompanyScopeWriteAudit carries the caller attribution recorded with an
// approved agent-written company scope change (audit_events row).
type CompanyScopeWriteAudit struct {
	ActorType      string
	ActorID        string
	TaskID         int64
	ConversationID int64
}

// CompanyScopeWriteResult is the outcome of an applied agent scope proposal.
type CompanyScopeWriteResult struct {
	CompanyID      int64
	CompanyCreated bool
	Renamed        bool
	Added          int
	Skipped        int
	Invalid        int
	Errors         []string
}

func previewRuleValue(r ParsedScope) string {
	switch r.Kind {
	case "domain":
		return r.Domain
	case "ip", "cidr":
		return r.Net
	default:
		return r.Value
	}
}

func previewRuleKey(r ParsedScope) string {
	switch r.Kind {
	case "domain":
		return "domain:" + r.Domain
	case "ip", "cidr":
		return "net:" + r.Net
	default:
		return r.Kind + ":" + r.Value
	}
}

func existingScopeRuleKeys(rules []ScopeRule) []string {
	keys := make([]string, 0, len(rules))
	for _, r := range rules {
		switch r.Kind {
		case "domain":
			keys = append(keys, "domain:"+r.Domain)
		case "ip", "cidr":
			keys = append(keys, "net:"+r.Net)
		default:
			keys = append(keys, r.Kind+":"+r.Value)
		}
	}
	sort.Strings(keys)
	return keys
}

func companyScopeWriteDigest(nkey, name, logo string, companyID int64, existingName string, existingKeys []string, planned []CompanyScopePreviewRule, invalid int) string {
	payload := map[string]any{
		"nkey":           nkey,
		"name":           name,
		"logo":           logo,
		"company_id":     companyID,
		"existing_name":  existingName,
		"existing_rules": existingKeys,
		"rules":          planned,
		"invalid":        invalid,
	}
	raw, _ := json.Marshal(payload)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// PreviewScopeWrite reports what an add_company_scope call would change,
// without writing anything: whether the company exists (or would be created),
// whether its display name / logo would change, which rules would be added or
// skipped, and how many assets are currently attributed to the company.
func (s *CompanyStore) PreviewScopeWrite(name, logo string, inputs []ScopeInput) (*CompanyScopeWritePreview, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("company name is required")
	}
	logo = strings.TrimSpace(logo)
	if err := ValidateCompanyScopeInputBounds(inputs); err != nil {
		return nil, err
	}
	rules, invalid, validationErrors := parseScopeInputs(inputs)
	if err := validateParsedScopeBounds(rules); err != nil {
		return nil, err
	}
	nkey := companyNKey(name)
	pv := &CompanyScopeWritePreview{
		CompanyName:      name,
		Invalid:          invalid,
		ValidationErrors: validationErrors,
	}
	var existingName string
	var existingLogo sql.NullString
	var existingID int64
	err := s.db.QueryRow(`SELECT id, name, logo FROM companies WHERE nkey = $1`, nkey).
		Scan(&existingID, &existingName, &existingLogo)
	var existingKeys []string
	switch {
	case errors.Is(err, sql.ErrNoRows):
		pv.CompanyWillBeCreated = true
	case err != nil:
		return nil, err
	default:
		pv.CompanyExists = true
		pv.CompanyID = existingID
		pv.CompanyName = existingName
		pv.PreviousName = existingName
		pv.NameWillChange = existingName != name
		pv.LogoWillChange = logo != "" && (!existingLogo.Valid || existingLogo.String != logo)
		scope, err := s.GetScope(existingID)
		if err != nil {
			return nil, err
		}
		existingKeys = existingScopeRuleKeys(scope)
		pv.ExistingRules = len(scope)
		if err := s.db.QueryRow(`SELECT count(*) FROM assets WHERE company_id = $1`, existingID).Scan(&pv.AssetsInCompany); err != nil {
			return nil, err
		}
	}
	seen := map[string]bool{}
	pv.Rules = make([]CompanyScopePreviewRule, 0, len(rules))
	for _, r := range rules {
		key := previewRuleKey(r)
		dup := seen[key]
		if !dup && pv.CompanyExists {
			exists, err := s.scopeRuleExists(existingID, r)
			if err != nil {
				return nil, err
			}
			dup = exists
		}
		seen[key] = true
		if dup {
			pv.WillSkip++
		} else {
			pv.WillAdd++
		}
		pv.Rules = append(pv.Rules, CompanyScopePreviewRule{Kind: r.Kind, Value: previewRuleValue(r), Raw: r.Raw})
	}
	pv.Digest = companyScopeWriteDigest(nkey, name, logo, existingID, existingName, existingKeys, pv.Rules, invalid)
	return pv, nil
}

// scopeRuleExists reports whether the company already stores this rule, using
// the same uniqueness predicates as insertScopeRuleTx (so a preview's skip
// count matches what the write would actually insert).
func (s *CompanyStore) scopeRuleExists(companyID int64, r ParsedScope) (bool, error) {
	var exists bool
	var err error
	switch r.Kind {
	case "domain":
		err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM company_scope WHERE company_id = $1 AND kind = 'domain' AND domain = $2)`,
			companyID, r.Domain).Scan(&exists)
	case "ip", "cidr":
		err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM company_scope WHERE company_id = $1 AND net = $2::cidr)`,
			companyID, r.Net).Scan(&exists)
	case "icp", "keyword":
		err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM company_scope WHERE company_id = $1 AND kind = $2 AND value = $3)`,
			companyID, r.Kind, r.Value).Scan(&exists)
	default:
		return false, fmt.Errorf("unsupported company scope kind %q", r.Kind)
	}
	return exists, err
}

// ApplyAgentScopeProposal stores a task-level agent's company scope proposal
// after operator approval. The rules are ALWAYS written with
// approved_by_operator=false: they are stored for review but never widen
// task_scope_egress or scope-derived asset attribution until an operator
// approves them in the Companies page. The company upsert, the rules and the
// audit row commit together.
func (s *CompanyStore) ApplyAgentScopeProposal(name, logo string, inputs []ScopeInput, reason string, audit CompanyScopeWriteAudit) (CompanyScopeWriteResult, error) {
	var out CompanyScopeWriteResult
	name = strings.TrimSpace(name)
	if name == "" {
		return out, fmt.Errorf("company name is required")
	}
	logo = strings.TrimSpace(logo)
	if err := ValidateCompanyScopeInputBounds(inputs); err != nil {
		return out, err
	}
	rules, invalid, validationErrors := parseScopeInputs(inputs)
	out.Invalid, out.Errors = invalid, validationErrors
	if err := validateParsedScopeBounds(rules); err != nil {
		return out, err
	}
	nkey := companyNKey(name)
	tx, err := s.db.Begin()
	if err != nil {
		return out, err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := lockCompanyScopeMutation(tx); err != nil {
		return out, err
	}
	var existingID int64
	var existingName string
	err = tx.QueryRow(`SELECT id, name FROM companies WHERE nkey = $1 FOR UPDATE`, nkey).Scan(&existingID, &existingName)
	var companyID int64
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if err := tx.QueryRow(`INSERT INTO companies(name, nkey, logo) VALUES ($1, $2, $3) RETURNING id`,
			name, nkey, nullableLogo(logo)).Scan(&companyID); err != nil {
			return out, err
		}
		out.CompanyCreated = true
	case err != nil:
		return out, err
	default:
		if _, err := tx.Exec(`UPDATE companies SET name = $2, logo = COALESCE($3, logo), updated_at = now() WHERE id = $1`,
			existingID, name, nullableLogo(logo)); err != nil {
			return out, err
		}
		companyID = existingID
		out.Renamed = existingName != name
	}
	added, skipped, needsAttribution, err := insertScopeRulesTx(tx, companyID, rules, reason, false)
	if err != nil {
		return out, err
	}
	if needsAttribution {
		warning, err := recomputeAttributionTx(tx)
		if err != nil {
			return out, fmt.Errorf("failed to recompute company attribution: %w", err)
		}
		logAttributionWarning(warning)
	}
	actorType := strings.TrimSpace(audit.ActorType)
	switch actorType {
	case "user", "agent", "system":
	default:
		actorType = "system"
	}
	actorID := strings.TrimSpace(audit.ActorID)
	if actorID == "" {
		actorID = "system"
	}
	var taskArg any
	if audit.TaskID > 0 {
		taskArg = audit.TaskID
	}
	after, _ := json.Marshal(map[string]any{
		"company":                   name,
		"company_id":                companyID,
		"company_created":           out.CompanyCreated,
		"company_renamed":           out.Renamed,
		"added":                     added,
		"skipped":                   skipped,
		"invalid":                   invalid,
		"reason":                    reason,
		"approved_by_operator":      false,
		"conversation_id":           audit.ConversationID,
		"task_scope_egress_touched": false,
		"validation_errors":         validationErrors,
	})
	if _, err := tx.Exec(`INSERT INTO audit_events
(actor_type, actor_id, company_id, task_id, action, target, after)
VALUES ($1, $2, $3, $4, 'company.scope.agent_write', $5, $6::jsonb)`,
		actorType, actorID, companyID, taskArg, fmt.Sprintf("company:%d", companyID), string(after)); err != nil {
		return out, err
	}
	if err := tx.Commit(); err != nil {
		return out, err
	}
	out.CompanyID = companyID
	out.Added, out.Skipped = added, skipped
	return out, nil
}

func nullableLogo(logo string) any {
	if logo == "" {
		return nil
	}
	return logo
}
