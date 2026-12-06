package db

import (
	"strings"
	"testing"
)

func TestBuildDSLWhereCastsCSegmentFromCIDR(t *testing.T) {
	for _, query := range []string{"c_segment==203.0.113.0/24", "c_segment=203.0.113"} {
		node, err := ParseDSL(query)
		if err != nil {
			t.Fatalf("ParseDSL(%q): %v", query, err)
		}
		where, _, err := buildDSLWhere(node)
		if err != nil {
			t.Fatalf("buildDSLWhere(%q): %v", query, err)
		}
		if !strings.Contains(where, "c_segment::text") {
			t.Fatalf("compiled %q to %q, want a text cast", query, where)
		}
	}
}
