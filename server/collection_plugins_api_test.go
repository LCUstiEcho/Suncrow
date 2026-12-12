package server

import "testing"

func TestCollectionPluginRoutesRegisterWithoutConflicts(t *testing.T) {
	s := &Server{}
	mux := newAPIMux()
	s.registerCollectionPluginRoutes(mux)
	if len(mux.perms) == 0 {
		t.Fatal("collection plugin routes were not registered")
	}
}
