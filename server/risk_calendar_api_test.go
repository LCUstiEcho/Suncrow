package server

import "testing"

func TestRiskCalendarLocationDefaultsToUTCAndHonorsConfiguration(t *testing.T) {
	t.Setenv("SUNCROW_RISK_TIMEZONE", "")
	loc, err := riskCalendarLocation()
	if err != nil || loc.String() != "UTC" {
		t.Fatalf("default location = %v, err %v", loc, err)
	}

	t.Setenv("SUNCROW_RISK_TIMEZONE", "Asia/Shanghai")
	loc, err = riskCalendarLocation()
	if err != nil || loc.String() != "Asia/Shanghai" {
		t.Fatalf("configured location = %v, err %v", loc, err)
	}

	t.Setenv("SUNCROW_RISK_TIMEZONE", "not/a-timezone")
	if _, err := riskCalendarLocation(); err == nil {
		t.Fatal("invalid timezone must be rejected")
	}
}

func TestRiskCalendarPageParameters(t *testing.T) {
	if got, err := riskCalendarPageParam("", 40); err != nil || got != 40 {
		t.Fatalf("default page size = %d, err %v", got, err)
	}
	if got, err := riskCalendarPageParam("100", 40); err != nil || got != 100 {
		t.Fatalf("max page size = %d, err %v", got, err)
	}
	for _, raw := range []string{"0", "101", "nope"} {
		if _, err := riskCalendarPageParam(raw, 40); err == nil {
			t.Fatalf("invalid page size %q was accepted", raw)
		}
	}
	if got, err := riskCalendarOffsetParam("20"); err != nil || got != 20 {
		t.Fatalf("offset = %d, err %v", got, err)
	}
	for _, raw := range []string{"-1", "nope"} {
		if _, err := riskCalendarOffsetParam(raw); err == nil {
			t.Fatalf("invalid offset %q was accepted", raw)
		}
	}
}
