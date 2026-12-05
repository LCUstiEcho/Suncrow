package enrich

import (
	"os"
	"testing"

	"github.com/LCUstiEcho/suncrow/db"
)

func TestMain(m *testing.M) {
	db.SuffixTestDatabase("enrich")
	os.Exit(m.Run())
}
