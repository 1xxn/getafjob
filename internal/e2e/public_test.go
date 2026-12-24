//go:build e2e

package e2e

import (
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"
)

var sizes = []struct {
	name          string
	width, height int
	scheme        string
}{{"desktop-light", 1440, 900, "light"}, {"phone-dark", 375, 812, "dark"}}

// The pages without an account: the product page in both languages, sign-up, sign-in and the legal pages.
func TestPublicPages(t *testing.T) {
	for _, v := range sizes {
		t.Run(v.name, func(t *testing.T) {
			b, err := shared.Incognito()
			must(t, err)
			tab := OpenIn(t, b, v.width, v.height, v.scheme)
			for _, p := range []string{"/", "/?lang=de", "/signup", "/login", "/imprint", "/terms", "/privacy"} {
				tab.Go(p)
				tab.El("main h1")
				tab.NoOverflow(p)
				tab.Axe(p)
				tab.FullShot(p)
			}
			tab.Go("/?lang=de")
			if got := tab.Text("return document.documentElement.lang"); got != "de" {
				t.Errorf("?lang=de shows %s", got)
			}

			// Signing in answers the same for an address without an account.
			tab.Go("/login")
			must(t, tab.El("input[name=email]").Input("nobody@example.org"))
			tab.Click(`form[data-login] button[type="submit"]`)
			tab.WaitFor("document.readyState === 'complete' && !document.querySelector('form[data-login]')")
			tab.EvalAsync("await document.activeViewTransition?.finished.catch(() => {}); return 1") // as Tab.Go does
			tab.El("body.pub .pub-head h1")
			tab.NoOverflow("sent")
			tab.Axe("sent")
			tab.Shot("sent")
		})
	}
}

// A visitor leaves an address on the product page, opens the link in the mail and lands in the onboarding.
func TestSignUp(t *testing.T) {
	mailpit := os.Getenv("GETAFJOB_E2E_MAILPIT")
	if mailpit == "" {
		t.Skip("GETAFJOB_E2E_MAILPIT not set: no mail to read")
	}
	b, err := shared.Incognito()
	must(t, err)
	tab := OpenIn(t, b, 1440, 900, "light")
	tab.Go("/")
	if !tab.Has("#hero-email") {
		t.Fatal("no sign-up on the product page: the stack needs GETAFJOB_SIGNUP=open and an operator (compose.dev.yaml)")
	}
	email := "e2e-signup-" + strconv.FormatInt(time.Now().UnixNano(), 36) + "@example.org"
	since := time.Now().Add(-2 * time.Second)
	must(t, tab.El("#hero-email").Input(email))
	tab.Click(`.site-hero button[type="submit"]`)
	tab.WaitFor("location.pathname === '/signup' && !document.querySelector('.site-form')")
	tab.Shot("sent")
	link, err := mailLink(mailpit, email, since)
	must(t, err)
	u, err := url.Parse(link)
	must(t, err)
	tab.Go(u.RequestURI())
	tab.Axe("create account")
	tab.Shot("account")
	must(t, tab.El(`input[name="name"]`).Input("Jonas Beispiel"))
	tab.Click(`main form button[type="submit"]`)
	tab.WaitWithin(15*time.Second, "document.querySelector('.setup[data-setup-step=\"cv\"]')")
	tab.Go("/")
	tab.El(`[data-autopilot="setup"]`)
}
