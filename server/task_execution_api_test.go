package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestWriteTaskExecutionErrorStatus(t *testing.T) {
	cases := []struct {
		err  error
		code int
	}{
		{fmt.Errorf("%w: no active authorization", db.ErrTaskExecutionForbidden), http.StatusForbidden},
		{fmt.Errorf("%w: no runner", db.ErrTaskExecutionNotReady), http.StatusConflict},
		{db.ErrTaskExecutionInvalid, http.StatusBadRequest},
		{db.ErrEgressCapacity, http.StatusConflict},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		writeTaskExecutionError(rec, tc.err)
		if rec.Code != tc.code {
			t.Errorf("%v: status = %d, want %d", tc.err, rec.Code, tc.code)
		}
	}
}
