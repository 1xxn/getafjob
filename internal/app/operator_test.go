package app

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/identity/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/operator"
	operatorstore "github.com/1xxn/getafjob/internal/operator/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
)

// A new command has to say whether the log needs it.
func TestEveryCommandIsLoggedOrOnlyReads(t *testing.T) {
	quiet := []string{"check-config", "env", "gen-secret", "gen-vapid-key", "load-test", "demo", "status"}
	cmds := adminCommands()
	for name, c := range cmds {
		if (c.code == "") != slices.Contains(quiet, name) {
			t.Errorf("admin %s: code %q", name, c.code)
		}
	}
	for _, m := range regexp.MustCompile(`(?m)^  ([a-z-]+) {2,}`).FindAllStringSubmatch(adminUsage, -1) {
		if _, ok := cmds[m[1]]; !ok {
			t.Errorf("the help names admin %s, which does not exist", m[1])
		}
		delete(cmds, m[1])
	}
	for name := range cmds {
		t.Errorf("the help does not name admin %s", name)
	}
}

func TestCommandLineWritesTheOperatorLog(t *testing.T) {
	dsn, pw := dbtest.AppURL(t)
	vars := map[string]string{"GETAFJOB_DATABASE_URL": dsn.Reveal(), "GETAFJOB_DATABASE_PASSWORD": pw.Reveal(), "GETAFJOB_PUBLIC_URL": "https://jobs.example.org"}
	pool, err := db.Open(t.Context(), dsn, pw, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ids := identity.NewService(pgstore.New(pool), nil, &url.URL{Scheme: "https", Host: "jobs.example.org"})
	account := func(email string, role identity.Role) uuid.UUID {
		link, _, err := ids.Invite(t.Context(), identity.InviteRequest{Email: email, Role: role})
		if err != nil {
			t.Fatal(err)
		}
		u, _, err := ids.AcceptInvitation(t.Context(), link[strings.LastIndex(link, "/")+1:], "Max", "en")
		if err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	owner, user := account("owner@example.org", identity.RoleOwner), account("max@example.org", identity.RoleUser)
	for _, args := range [][]string{
		{"user-plan", "-email", "max@example.org"}, // only shows
		{"user-plan", "-email=max@example.org", "-per-month", "50", "-reason", "beta tester"},
		{"disable", "-email", "max@example.org"},
		{"disable", "-email", "nobody@example.org"}, // fails
		{"maintenance", "status"},
		{"maintenance", "on", "-message", "back at noon"},
		{"reset-passkeys", "-email", "owner@example.org"},
	} {
		env, _, errb := testEnv(vars)
		if code := Main(t.Context(), append([]string{"admin"}, args...), env); (code == ExitOK) == slices.Contains(args, "nobody@example.org") {
			t.Errorf("%v: %d %s", args, code, errb.String())
		}
	}
	log, _, err := operator.New(operatorstore.New(pool), operator.Options{}).Entries(t.Context(), operator.EntryFilter{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range slices.Backward(log) {
		if e.Source != operator.FromCommand || e.Actor != nil || strings.Contains(fmt.Sprint(e.Details), "@") {
			t.Errorf("entry %+v", e)
		}
		who := "nobody"
		if e.Subject != nil {
			who = map[uuid.UUID]string{owner: "owner", user: "max"}[*e.Subject]
		}
		got = append(got, e.Code+" "+who)
	}
	if want := []string{operator.CodeGift + " max", "admin.user_disabled max", "admin.maintenance_changed nobody", "admin.passkeys_reset owner"}; !slices.Equal(got, want) {
		t.Errorf("log %v, want %v", got, want)
	}
}
