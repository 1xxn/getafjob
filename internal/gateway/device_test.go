package gateway_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/gateway"
	runnerv1 "github.com/1xxn/getafjob/internal/gen/proto/runner/v1"
	"github.com/1xxn/getafjob/internal/gen/proto/runner/v1/runnerv1connect"
	"github.com/1xxn/getafjob/internal/platform/db"
)

type publicSide struct {
	runs    runnerv1connect.RunnerServiceClient
	devices runnerv1connect.DeviceServiceClient
	url     string
}

func openPublic(t *testing.T, srv *gateway.Server) publicSide {
	t.Helper()
	hs := httptest.NewServer(srv.Public())
	t.Cleanup(hs.Close)
	c := connect.NewClient(connecthttp.NewTransport(hs.Client(), hs.URL))
	return publicSide{runs: runnerv1connect.NewRunnerServiceClient(c), devices: runnerv1connect.NewDeviceServiceClient(c), url: hs.URL}
}

func (p publicSide) pair(t *testing.T, srv *gateway.Server, u uuid.UUID) string {
	t.Helper()
	code, _, err := srv.Devices.Code(t.Context(), u)
	if err != nil {
		t.Fatal(err)
	}
	x, err := p.devices.Pair(t.Context(), &runnerv1.PairRequest{Code: code, Name: "Laptop", System: "windows", Version: "1.0.0"})
	if err != nil || x.GetToken() == "" {
		t.Fatalf("pair: %v", err)
	}
	return x.GetToken()
}

// A user's computer connects with a code, gets only the runs of its user, and loses them the moment it is disconnected.
func TestDeviceWay(t *testing.T) {
	pool, apps, inner, _, srv := setupWithServer(t)
	ctx, out := t.Context(), openPublic(t, srv)
	u := queue(t, pool, apps)
	var erika uuid.UUID
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "INSERT INTO users (email) VALUES ('erika@example.org') RETURNING id").Scan(&erika)
	}); err != nil {
		t.Fatal(err)
	}
	for _, x := range []uuid.UUID{u, erika} {
		if err := apps.SaveSettings(ctx, x, application.Settings{Level: application.LevelAutonomous, RunnerChoice: application.RunnerHomeRunner, DailyLimit: 10}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := out.devices.Pair(ctx, &runnerv1.PairRequest{Code: "WRONG-ONE", Name: "x", System: "linux"}); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("a wrong code: %v", err)
	}
	hers, his := out.pair(t, srv, erika), out.pair(t, srv, u)

	for what, call := range map[string]func() error{
		"the secret of the server's runners from outside": func() error {
			_, err := out.runs.Lease(with(ctx, secret), &runnerv1.LeaseRequest{RunnerId: "x"})
			return err
		},
		"a computer on the internal address": func() error {
			_, err := inner.Lease(with(ctx, his), &runnerv1.LeaseRequest{RunnerId: "x"})
			return err
		},
		"no token": func() error { _, err := out.devices.Report(ctx, &runnerv1.ReportRequest{}); return err },
	} {
		if err := call(); codeOf(err) != connect.CodeUnauthenticated {
			t.Errorf("%s: %v", what, err)
		}
	}

	if l, err := inner.Lease(with(ctx, secret), &runnerv1.LeaseRequest{RunnerId: "server"}); err != nil || l.GetRun() != nil {
		t.Fatalf("the server took what goes out from the user's computer: %v, %v", l.GetRun(), err)
	}
	if l, err := out.runs.Lease(with(ctx, hers), &runnerv1.LeaseRequest{RunnerId: "x"}); err != nil || l.GetRun() != nil {
		t.Fatalf("her computer got a run: %v, %v", l.GetRun(), err)
	}
	l, err := out.runs.Lease(with(ctx, his), &runnerv1.LeaseRequest{RunnerId: "x"})
	if err != nil || l.GetRun().GetProfile()["personal.first_name"] != "Max" {
		t.Fatalf("his computer: %v, %v", l.GetRun(), err)
	}
	run := with(ctx, l.GetRun().GetToken())
	if _, err := out.runs.Checkpoint(run, &runnerv1.CheckpointRequest{Step: "fill", Page: 1, Url: "https://jobs.example.org/1", DataJson: []byte("{}"), Screenshot: append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 200<<10)...)}); err != nil {
		t.Fatalf("a large step of a run: %v", err)
	}
	r, err := out.devices.Report(with(ctx, his), &runnerv1.ReportRequest{Version: "1.0.1"})
	if err != nil || r.GetLast().GetCompany() != "Acme" || !r.GetLast().GetRunning() {
		t.Fatalf("report: %v, %v", r, err)
	}

	list, err := srv.Devices.List(ctx, u)
	if err != nil || len(list) != 1 || list[0].Version != "1.0.1" {
		t.Fatalf("list: %+v, %v", list, err)
	}
	if err := srv.Devices.Remove(ctx, u, list[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := out.runs.Lease(with(ctx, his), &runnerv1.LeaseRequest{RunnerId: "x"}); codeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("a disconnected computer asks for work: %v", err)
	}
	if _, err := out.runs.BeginSubmit(run, &runnerv1.BeginSubmitRequest{}); codeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("a disconnected computer sends: %v", err)
	}
	if _, err := out.devices.Leave(with(ctx, hers), &runnerv1.LeaveRequest{}); err != nil {
		t.Fatal(err)
	}
	if list, err := srv.Devices.List(ctx, erika); err != nil || len(list) != 0 {
		t.Fatalf("after it left: %v, %v", list, err)
	}
}

func TestPublicSideIsBounded(t *testing.T) {
	_, _, _, _, srv := setupWithServer(t)
	out := openPublic(t, srv)
	post := func(path, token string, size int) int {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, out.url+path, strings.NewReader(`{"code":"`+strings.Repeat("A", size)+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		return res.StatusCode
	}
	if got := post("/runner.v1.RunnerService/Checkpoint", "nobody", 1<<20); got == http.StatusOK || got == http.StatusInternalServerError {
		t.Errorf("a large body without a run: %d", got)
	}
	last := 0
	for range 12 {
		last = post("/runner.v1.DeviceService/Pair", "", 8)
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("the twelfth code in a row: %d", last)
	}
	srv.DevicesOn = func(context.Context) bool { return false }
	if got := post("/runner.v1.DeviceService/Report", "", 8); got != http.StatusNotFound {
		t.Errorf("switched off: %d", got)
	}
}
