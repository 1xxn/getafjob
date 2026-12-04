package web_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// The place field offers places in the user's language, only to signed-in users (#598).
func TestSuggestPlaces(t *testing.T) {
	a := newApp(t)
	if rec := a.do(http.MethodGet, "/places?q=m%C3%BCn", nil, "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("without a session: %d", rec.Code)
	}
	session := signedIn(t, a)
	rec := a.do(http.MethodGet, "/places?q=m%C3%BCn", nil, session, nil)
	var got []struct{ Value, Label string }
	if err := json.Unmarshal(rec.Body.Bytes(), &got); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("%d %v %s", rec.Code, err, rec.Body)
	}
	if len(got) == 0 || got[0].Value != "Munich" || got[0].Label != "DE" {
		t.Errorf("suggestions %+v, want Munich first", got)
	}
	page := a.do(http.MethodGet, "/settings/search", nil, session, nil).Body.String()
	if !strings.Contains(page, `data-tags-suggest="/places"`) {
		t.Error("the place field offers no places")
	}
}
