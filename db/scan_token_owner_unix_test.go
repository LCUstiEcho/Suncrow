//go:build unix

package db

import "testing"

func TestScanNodeFileID(t *testing.T) {
	t.Setenv("SUNCROW_SCAN_NODE_UID", "")
	if got, err := scanNodeFileID("SUNCROW_SCAN_NODE_UID"); err != nil || got != defaultScanNodeFileID {
		t.Fatalf("default scan node uid = %d, err=%v", got, err)
	}
	t.Setenv("SUNCROW_SCAN_NODE_UID", "1234")
	if got, err := scanNodeFileID("SUNCROW_SCAN_NODE_UID"); err != nil || got != 1234 {
		t.Fatalf("configured scan node uid = %d, err=%v", got, err)
	}
	t.Setenv("SUNCROW_SCAN_NODE_UID", "nope")
	if _, err := scanNodeFileID("SUNCROW_SCAN_NODE_UID"); err == nil {
		t.Fatal("invalid scan node uid was accepted")
	}
}
