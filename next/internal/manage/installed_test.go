package manage

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/management"
)

func TestInstallConflictCodes(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{
		{fmt.Errorf("%w: the files are not the ones you were shown", packages.ErrChanged), "changed"},
		{fmt.Errorf("%w: acme/x is pinned", packages.ErrConflict), "conflict"},
	} {
		rec := httptest.NewRecorder()
		WriteInstalled(rec, management.Package{}, tc.err, func(string) string { return "" })
		var body management.ErrorBody
		if rec.Code != http.StatusConflict || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Error.Code != tc.code {
			t.Errorf("%v = %d %s, want 409 %s", tc.err, rec.Code, rec.Body, tc.code)
		}
	}
}
