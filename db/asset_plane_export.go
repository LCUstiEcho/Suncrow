package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

var ErrAssetPlaneInvalidType = errors.New("invalid_type")

var assetPlaneKindOrder = map[string][]string{
	AssetPlaneIntranet: {"host", "ad_domain", "identity", "service", "app", "endpoint"},
	AssetPlaneCloud:    {"aad_tenant", "identity_principal", "app_sp", "device"},
}

// AssetPlaneKinds returns the item kinds of a plane in export sheet order.
func AssetPlaneKinds(plane string) []string {
	return assetPlaneKindOrder[plane]
}

// NormalizeAssetPlaneKind maps an export/list type parameter to a plane kind.
// Empty, "all" and "overview" mean no type filter.
func NormalizeAssetPlaneKind(plane, raw string) (string, error) {
	kind := strings.TrimSpace(raw)
	if kind == "" || kind == "all" || kind == "overview" {
		return "", nil
	}
	for _, candidate := range assetPlaneKindOrder[plane] {
		if candidate == kind {
			return kind, nil
		}
	}
	return "", ErrAssetPlaneInvalidType
}

// AssetPlaneExporter pins one filtered plane query inside a read-only
// REPEATABLE READ transaction so page-by-page export never misses or repeats
// rows while writers keep working.
type AssetPlaneExporter struct {
	ctx       context.Context
	tx        *sql.Tx
	plane     string
	union     string
	whereSQL  string
	order     string
	args      []any
	total     int
	offset    int
	pageSize  int
	exhausted bool
}

// BeginAssetPlaneExport validates the filter, opens the snapshot transaction
// and counts the matching rows.
func (s *AssetPlaneStore) BeginAssetPlaneExport(filter AssetPlaneFilter, pageSize int) (*AssetPlaneExporter, error) {
	return s.BeginAssetPlaneExportContext(context.Background(), filter, pageSize)
}

func (s *AssetPlaneStore) BeginAssetPlaneExportContext(ctx context.Context, filter AssetPlaneFilter, pageSize int) (*AssetPlaneExporter, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !validAssetPlane(filter.Plane) {
		return nil, fmt.Errorf("invalid asset plane %q", filter.Plane)
	}
	if err := validateAssetPlaneStructuredFilter(filter.Plane, filter); err != nil {
		return nil, err
	}
	tag, err := ValidateAssetTagFilter(filter.Tag)
	if err != nil {
		return nil, err
	}
	filter.Tag = tag
	sortKey, orderDir, err := NormalizeAssetPlaneSort(filter.Sort, filter.Order)
	if err != nil {
		return nil, err
	}
	filter.Sort, filter.Order = sortKey, orderDir
	union, err := s.itemUnion(filter.Plane)
	if err != nil {
		return nil, err
	}
	whereSQL, args, order := buildItemFilterSQL(filter.Plane, filter, nil)
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	var total int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM (`+union+`) q WHERE `+whereSQL, args...).Scan(&total); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if pageSize <= 0 {
		pageSize = 200
	}
	return &AssetPlaneExporter{
		ctx: ctx, tx: tx, plane: filter.Plane, union: union, whereSQL: whereSQL,
		order: order, args: args, total: total, pageSize: pageSize,
	}, nil
}

// Total is the number of rows matching the export filter at snapshot time.
func (e *AssetPlaneExporter) Total() int { return e.total }

// NextPage returns the next page of items, or nil once exhausted.
func (e *AssetPlaneExporter) NextPage() ([]AssetPlaneItem, error) {
	if err := e.ctx.Err(); err != nil {
		return nil, err
	}
	if e.exhausted || e.offset >= e.total {
		e.exhausted = true
		return nil, nil
	}
	items, err := queryPlaneItems(e.tx, e.plane, e.union, e.whereSQL, e.order, e.args, e.pageSize, e.offset)
	if err != nil {
		return nil, err
	}
	e.offset += len(items)
	if len(items) < e.pageSize {
		e.exhausted = true
	}
	return items, nil
}

// Close releases the snapshot transaction.
func (e *AssetPlaneExporter) Close() error {
	e.exhausted = true
	if e.tx == nil {
		return nil
	}
	err := e.tx.Rollback()
	e.tx = nil
	if errors.Is(err, sql.ErrTxDone) {
		return nil
	}
	return err
}
