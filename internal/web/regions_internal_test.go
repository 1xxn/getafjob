package web

import (
	"testing"

	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/web/views"
)

// A region reads in the language of the page, however it was typed.
func TestRegionsInTheReadersLanguage(t *testing.T) {
	for _, c := range []struct {
		l    i18n.Locale
		in   []string
		want string
	}{
		{i18n.DE, []string{"Germany"}, "remote in Deutschland"}, {i18n.EN, []string{"Deutschland"}, "remote in Germany"},
		{i18n.DE, []string{"EU"}, "remote in der EU"}, {i18n.EN, []string{"EU"}, "remote in the EU"},
		{i18n.DE, []string{"Germany", "Switzerland"}, "remote in Deutschland oder der Schweiz"}, {i18n.DE, []string{"Netherlands"}, "remote in den Niederlanden"},
		{i18n.EN, []string{"USA"}, "remote in the USA"}, {i18n.DE, []string{"Bavaria"}, "remote in Bavaria"},
	} {
		if got := remoteIn(views.WithLocale(t.Context(), c.l), c.in); got != c.want {
			t.Errorf("%s %v: %q, want %q", c.l, c.in, got, c.want)
		}
	}
}
