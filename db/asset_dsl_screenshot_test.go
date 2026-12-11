package db

import (
	"fmt"
	"testing"
	"time"
)

func TestQueryDSLHasScreenshot(t *testing.T) {
	d, assets, _ := testSetup(t)
	t.Cleanup(func() { d.Close() })

	marker := fmt.Sprintf("shot%d.com", time.Now().UnixNano())
	var withShot, withoutShot int64
	if err := d.QueryRow(`INSERT INTO assets(type,url,service_type,domain,root_domain,screenshot_artifact_id,last_seen)
		VALUES ('service',$1,'http',$2,$3,424242,now()) RETURNING id`,
		"http://a."+marker+"/", "a."+marker, marker).Scan(&withShot); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`INSERT INTO assets(type,url,service_type,domain,root_domain,last_seen)
		VALUES ('service',$1,'http',$2,$3,now()) RETURNING id`,
		"http://b."+marker+"/", "b."+marker, marker).Scan(&withoutShot); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupExec(t, d, `DELETE FROM assets WHERE id=ANY($1::bigint[])`, []int64{withShot, withoutShot})
	})

	for _, c := range []struct {
		dsl  string
		want int64
	}{
		{"root_domain==" + marker + " AND has_screenshot=true", withShot},
		{"root_domain==" + marker + " AND has_screenshot=1", withShot},
		{"root_domain==" + marker + " AND has_screenshot=false", withoutShot},
		{"root_domain==" + marker + " AND has_screenshot!=true", withoutShot},
	} {
		got, err := assets.QueryDSL(c.dsl, "service", 0, 50, 0)
		if err != nil {
			t.Fatalf("%s: %v", c.dsl, err)
		}
		if len(got) != 1 || got[0].ID != c.want {
			ids := []int64{}
			for _, a := range got {
				ids = append(ids, a.ID)
			}
			t.Errorf("%s: got ids %v, want [%d]", c.dsl, ids, c.want)
		}
	}

	if err := ValidateDSL("has_screenshot=maybe"); err == nil {
		t.Error("non-boolean value accepted")
	}
}
