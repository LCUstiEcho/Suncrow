package server

import (
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestCollectionPluginRoutesRegisterWithoutConflicts(t *testing.T) {
	s := &Server{}
	mux := newAPIMux()
	s.registerCollectionPluginRoutes(mux)
	if len(mux.perms) == 0 {
		t.Fatal("collection plugin routes were not registered")
	}
}

func TestCollectionPluginSyncIntervalValues(t *testing.T) {
	manual, hourly := 0, 60
	cases := []struct {
		name string
		body collectionPluginSourceReq
		want int
	}{
		{name: "default", body: collectionPluginSourceReq{}, want: db.CollectionPluginDefaultSyncIntervalMinutes},
		{name: "manual", body: collectionPluginSourceReq{SyncIntervalMinutes: &manual}, want: 0},
		{name: "explicit", body: collectionPluginSourceReq{SyncIntervalMinutes: &hourly}, want: 60},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := collectionPluginSyncInterval(tc.body); got != tc.want {
				t.Fatalf("interval=%d, want %d", got, tc.want)
			}
		})
	}
}
