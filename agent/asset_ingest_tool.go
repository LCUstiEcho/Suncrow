package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	acperm "github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
	"github.com/LCUstiEcho/suncrow/assetplane"
)

// ingestAssetObservations is the generic AI write-back tool for external,
// intranet and cloud observations. Trusted provenance, company scope, actor
// and observation time are injected by the server; the model cannot set them.
func (t *ToolSet) ingestAssetObservations() actool.CoreTool {
	const name = "ingest_asset_observations"
	return actool.Build(actool.Spec{
		Name: name,
		Description: "Ingest observed external, intranet or cloud assets through the unified asset pipeline. " +
			"Use plane=external for the six external asset kinds (root_domain, ip, subdomain, app, service, endpoint); " +
			"plane=intranet for host, ad_domain, identity, service, app, endpoint; " +
			"plane=cloud for aad_tenant, identity_principal, app_sp, device. Cloud PIM/conditional-access/RBAC/federation/Intune configuration cannot be written here. " +
			"Max 200 items and 400 relations per call. Every item must use identifiers/fields supported by its kind; put short redacted evidence in evidence.summary (never passwords, tokens, cookies, raw files or full command output). " +
			"Statuses are explicit: created/updated/unchanged/linked mean the object is in the asset plane; candidate/conflict means it is pending operator review and must NOT be claimed as stored; rejected means fix the parameters or report the limitation. " +
			"Returns {batch_id, plane, counts, items:[{index, client_id, status, ref_id, candidate_id, warnings}]}; ref_id can be used by report_finding.asset_ref_ids and record_fact.",
		Schema: obj(map[string]any{
			"plane": map[string]any{
				"type":        "string",
				"enum":        []string{assetplane.PlaneExternal, assetplane.PlaneIntranet, assetplane.PlaneCloud},
				"description": "Resource plane: external, intranet or cloud.",
			},
			"company_id":       intp("Company id. Required when the task covers multiple approved companies; a single approved company is injected automatically."),
			"network_scope_id": intp("Optional intranet network scope id; must belong to the same company."),
			"items": map[string]any{
				"type":        "array",
				"description": "Observations to ingest (1-200 items).",
				"items": obj(map[string]any{
					"client_id":     str("Optional client identifier unique within this call, used by relations."),
					"kind":          str("Item kind supported by the selected plane."),
					"target_ref_id": intp("Optional existing asset ref_id to append an observation to (same company and plane only)."),
					"identifiers":   map[string]any{"type": "object", "description": "Structured identifiers supported by the kind (e.g. ip, fqdn, ad_object_guid, tenant_id, app_id)."},
					"fields":        map[string]any{"type": "object", "description": "Structured fields supported by the kind."},
					"evidence":      map[string]any{"type": "object", "description": "Short redacted evidence summary; never credentials or raw responses."},
					"confidence":    map[string]any{"type": "number", "description": "Confidence between 0 and 1."},
				}, "kind"),
			},
			"relations": map[string]any{
				"type":        "array",
				"description": "Optional relations between items in this call or existing ref_ids (max 400).",
				"items": obj(map[string]any{
					"from_client_id": str("Source item client_id in this call."),
					"to_client_id":   str("Target item client_id in this call."),
					"to_ref_id":      intp("Existing target ref_id in the same company and plane."),
					"from_ref_id":    intp("Existing source ref_id in the same company and plane."),
					"kind":           str("Relation kind, e.g. member_of, exposes_service, synced_from."),
					"direction":      str("directed (default) or undirected."),
					"state":          str("observed (default), inferred or candidate."),
					"confidence":     map[string]any{"type": "number", "description": "Confidence between 0 and 1."},
					"evidence":       map[string]any{"type": "object", "description": "Short redacted evidence summary."},
				}, "kind"),
			},
		}, "plane", "items"),
		Permissions: func(context.Context, json.RawMessage, acperm.Context) acperm.Decision { return acperm.Allowed() },
		Run: func(ctx context.Context, in json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
			return t.needExploration(name, func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
				return t.runIngestAssetObservations(ctx, in, tc)
			})(ctx, in)
		},
	})
}

func (t *ToolSet) runIngestAssetObservations(ctx context.Context, in json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	if err := t.refuseInTriage("ingest_asset_observations"); err != nil {
		return actool.Errorf(err.Error()), nil
	}
	if t.as == nil {
		return actool.Errorf("ingest_asset_observations is not enabled: AssetStore is not initialized"), nil
	}
	if len(in) > 1<<20 {
		return actool.Errorf("invalid input: observation payload is too large"), nil
	}
	var input struct {
		Plane          string                      `json:"plane"`
		CompanyID      int64                       `json:"company_id"`
		NetworkScopeID int64                       `json:"network_scope_id"`
		Items          []assetplane.IngestItem     `json:"items"`
		Relations      []assetplane.IngestRelation `json:"relations"`
	}
	dec := json.NewDecoder(bytes.NewReader(in))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&input); err != nil {
		return actool.Errorf("invalid input: " + err.Error()), nil
	}
	plane := strings.ToLower(strings.TrimSpace(input.Plane))
	if !assetplane.ValidPlane(plane) {
		return actool.Errorf("plane must be one of external, intranet, cloud"), nil
	}
	if input.NetworkScopeID < 0 || input.CompanyID < 0 {
		return actool.Errorf("company_id and network_scope_id must be positive"), nil
	}
	if len(input.Items) == 0 {
		return actool.Errorf("items must contain at least one observation"), nil
	}
	if len(input.Items) > assetplane.MaxAIToolItems {
		return actool.Errorf(fmt.Sprintf("items accepts at most %d observations; split the batch", assetplane.MaxAIToolItems)), nil
	}
	if len(input.Relations) > assetplane.MaxAIToolRelations {
		return actool.Errorf(fmt.Sprintf("relations accepts at most %d entries", assetplane.MaxAIToolRelations)), nil
	}
	if input.NetworkScopeID > 0 && plane != assetplane.PlaneIntranet {
		return actool.Errorf("network_scope_id is only valid for the intranet plane"), nil
	}
	companyID, allowedCompanies, err := t.resolveIngestCompanyScope(ctx, plane, input.CompanyID)
	if err != nil {
		return actool.Errorf(err.Error()), nil
	}
	now := time.Now().UTC()
	for i := range input.Items {
		item := &input.Items[i]
		if strings.EqualFold(strings.TrimSpace(item.Action), "delete") {
			return actool.Errorf("AI observations cannot delete assets; use an explicit operator action"), nil
		}
		// The service owns the trusted clock. Drop any model-supplied time and
		// let the service stamp the batch context time, so an idempotent replay
		// of the same tool call hashes the same payload.
		item.ObservedAt = nil
	}
	key := ""
	if tc != nil {
		key = strings.TrimSpace(tc.ToolUseID)
	}
	sourceID := t.ingestSourceID()
	idempotencyKey := fmt.Sprintf("%s:seq:%d", sourceID, now.UnixNano())
	if key != "" {
		idempotencyKey = fmt.Sprintf("%s:tool:%s", sourceID, key)
	}
	svc := t.as.AssetIngest()
	if svc == nil {
		return actool.Errorf("ingest_asset_observations is unavailable: database is not ready"), nil
	}
	inCtx := assetplane.IngestContext{
		SourceKind:          "agent",
		SourceID:            sourceID,
		ActorKind:           "agent",
		ActorID:             t.ingestActorID(),
		TaskID:              t.taskID,
		Method:              "ingest_asset_observations",
		Now:                 now,
		AllowedCompanies:    allowedCompanies,
		RestrictByCompanies: len(allowedCompanies) > 0,
	}
	result, err := svc.Ingest(ctx, inCtx, assetplane.IngestBatch{
		Plane:          plane,
		CompanyID:      companyID,
		NetworkScopeID: input.NetworkScopeID,
		Mode:           assetplane.ModeObservation,
		IdempotencyKey: idempotencyKey,
		OnError:        assetplane.OnErrorContinue,
		Items:          input.Items,
		Relations:      input.Relations,
	})
	if err != nil {
		return ingestToolError(err), nil
	}
	out := map[string]any{
		"batch_id": result.BatchID,
		"plane":    result.Plane,
		"counts":   result.Counts,
		"items":    result.Items,
		"replayed": result.Replayed,
	}
	return jsonResult(assetplane.RedactJSONValue(out))
}

func (t *ToolSet) ingestActorID() string {
	if value := strings.TrimSpace(t.worker); value != "" {
		return value
	}
	return "agent"
}

func (t *ToolSet) ingestSourceID() string {
	if t.taskID > 0 {
		return fmt.Sprintf("agent:task:%d", t.taskID)
	}
	return "agent:session:" + t.ingestActorID()
}

// ingestAuthorizedCompanies returns the trusted company scope for this run.
// Task-bound tool sets read the operator-approved task grants; task-less runs
// use the server-injected request context, falling back to the ToolSet field
// only for tests that build a ToolSet directly.
func (t *ToolSet) ingestAuthorizedCompanies(ctx context.Context) ([]int64, error) {
	if t.taskID > 0 {
		if t.as == nil {
			return nil, errors.New("asset store is not initialized")
		}
		return t.as.TaskApprovedCompanyIDs(t.taskID)
	}
	if allowed, ok := ingestAllowedCompaniesFromContext(ctx); ok {
		return allowed, nil
	}
	return append([]int64(nil), t.ingestCompanies...), nil
}

func (t *ToolSet) resolveIngestCompanyScope(ctx context.Context, plane string, requested int64) (int64, []int64, error) {
	allowed, err := t.ingestAuthorizedCompanies(ctx)
	if err != nil {
		return 0, nil, err
	}
	if len(allowed) == 0 {
		// External compatibility keeps the legacy unassigned behavior when no
		// company scope was approved and the caller did not request one.
		if plane == assetplane.PlaneExternal && requested <= 0 {
			return 0, nil, nil
		}
		return 0, nil, errors.New("no operator-authorized company scope is available; asset ingest is not allowed")
	}
	if requested <= 0 {
		if len(allowed) != 1 {
			return 0, nil, errors.New("multiple companies are authorized; pass company_id explicitly")
		}
		return allowed[0], allowed, nil
	}
	for _, id := range allowed {
		if id == requested {
			return requested, allowed, nil
		}
	}
	return 0, nil, errors.New("company_id is outside the authorized company scope")
}

func ingestToolError(err error) actool.Result {
	return actool.Errorf(ingestErrorText(err))
}

func ingestErrorText(err error) string {
	var ie *assetplane.IngestError
	if errors.As(err, &ie) {
		message := ie.Message
		if message == "" {
			message = ie.Code
		}
		return assetplane.RedactSecretPatterns(ie.Code+": "+message, nil)
	}
	return "asset ingest failed; retry or report the limitation"
}
