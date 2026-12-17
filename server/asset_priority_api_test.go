package server

import (
	"net/http/httptest"
	"testing"
)

func TestParsePriorityCompanyQuery(t *testing.T) {
	tests := []struct {
		name       string
		query      string
		wantID     int64
		unassigned bool
		wantErr    bool
	}{
		{name: "all companies", query: ""},
		{name: "company", query: "?company_id=42", wantID: 42},
		{name: "unassigned", query: "?unassigned=true", unassigned: true},
		{name: "unassigned wins over company", query: "?unassigned=1&company_id=42", unassigned: true},
		{name: "invalid company", query: "?company_id=zero", wantErr: true},
		{name: "non-positive company", query: "?company_id=0", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest("GET", "/api/asset-priorities"+tt.query, nil)
			companyID, unassigned, err := parsePriorityCompanyQuery(request)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if unassigned != tt.unassigned {
				t.Fatalf("unassigned=%v, want %v", unassigned, tt.unassigned)
			}
			gotID := int64(0)
			if companyID != nil {
				gotID = *companyID
			}
			if gotID != tt.wantID {
				t.Fatalf("companyID=%d, want %d", gotID, tt.wantID)
			}
		})
	}
}
