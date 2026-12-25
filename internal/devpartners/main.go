// Command devpartners runs the stand-ins for Stripe and for Google's sign-in, for the development stack
// (deploy/compose.partners.yaml) and for a local serve. Nothing here talks to Stripe or Google.
//
//	go run ./internal/devpartners -webhook http://localhost:8080/billing/webhook
//
// Stripe is at :8070 with three switches: /test/advance?days=31 lets time pass, /test/decline?on=1 makes every card fail
// and /test/retry charges open bills again. The sign-in is at :8071.
package main

import (
	"bytes"
	"flag"
	"log"
	"net/http"
	"time"

	"github.com/1xxn/getafjob/internal/billing/adapters/stripe/fakestripe"
	"github.com/1xxn/getafjob/internal/identity/adapters/oidc/fakeoidc"
)

func main() {
	webhook := flag.String("webhook", "http://localhost:8080/billing/webhook", "where the calls of the payment provider go")
	stripePublic := flag.String("stripe-public", "http://localhost:8070", "address of the payment pages for a browser")
	issuer := flag.String("issuer", "http://localhost:8071", "address of the sign-in for the application")
	issuerPublic := flag.String("issuer-public", "http://localhost:8071", "address of the sign-in for a browser")
	redirect := flag.String("redirect", "https://localhost:8443/login/google/callback", "where the sign-in leads back to")
	key := flag.String("key", "sk_test_standin", "API key")
	secret := flag.String("secret", "whsec_standin", "secret of the webhook")
	flag.Parse()

	pay := fakestripe.New(*key, *secret, *stripePublic)
	client := &http.Client{Timeout: 10 * time.Second}
	pay.Deliver = func(payload []byte, signature string) {
		req, err := http.NewRequest(http.MethodPost, *webhook, bytes.NewReader(payload)) //nolint:noctx // a development tool
		if err != nil {
			log.Print(err)
			return
		}
		req.Header.Set("Stripe-Signature", signature)
		res, err := client.Do(req)
		if err != nil {
			log.Print("webhook: ", err)
			return
		}
		_ = res.Body.Close()
		log.Print("webhook: ", res.Status)
	}
	sign, err := fakeoidc.New(*issuer, "standin", "standin")
	if err != nil {
		log.Fatal(err)
	}
	sign.Public, sign.Redirect = *issuerPublic, *redirect

	failed := make(chan error, 2)
	serve := func(addr string, h http.Handler) {
		failed <- (&http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 5 * time.Second}).ListenAndServe()
	}
	go serve(":8070", pay)
	go serve(":8071", sign)
	log.Print("stand-ins for Stripe at :8070 and for Google at :8071")
	log.Fatal(<-failed)
}
