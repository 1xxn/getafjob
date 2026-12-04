package web

import (
	"net/http"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/platform/places"
	"github.com/1xxn/getafjob/internal/web/views"
)

// placeSuggestions is how many places the place field offers at once.
const placeSuggestions = 8

// suggestPlaces offers places for the place fields (#598): the names starting with ?q=, in the reader's language,
// from the embedded place index; nothing about the typing leaves the instance.
func (s *Server) suggestPlaces(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		return
	}
	type option struct {
		Value string `json:"value"`
		Label string `json:"label"`
	}
	q := r.URL.Query().Get("q")
	if len(q) > 100 {
		q = q[:100]
	}
	locale := string(views.Locale(r.Context()))
	out := []option{}
	for _, p := range places.Suggest(q, placeSuggestions) {
		out = append(out, option{Value: p.Label(locale), Label: p.Country})
	}
	w.Header().Set("Cache-Control", "private, max-age=3600")
	writeJSON(w, http.StatusOK, out)
}
