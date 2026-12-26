package gateway_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/application"
	runnerv1 "github.com/1xxn/getafjob/internal/gen/proto/runner/v1"
	"github.com/1xxn/getafjob/internal/gen/proto/runner/v1/runnerv1connect"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/runner/browser"
)

// The extension gets steps, never a run; only for forms it can open; and a browser that comes back without its page ends
// the run, which is queued again.
func TestExtensionWay(t *testing.T) {
	pool, apps, inner, _, srv := setupWithServer(t)
	apps.WithDevices(func(context.Context) map[string]application.DeviceRule {
		return map[string]application.DeviceRule{"greenhouse": application.DevicePreferred}
	}).WithoutGap()
	ctx := t.Context()
	u := queue(t, pool, apps)
	hs := httptest.NewServer(srv.Public())
	defer hs.Close()
	c := connect.NewClient(connecthttp.NewTransport(hs.Client(), hs.URL))
	ext, out := runnerv1connect.NewExtensionServiceClient(c), openPublic(t, srv)
	code, _, err := srv.Devices.Code(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	p, err := out.devices.Pair(ctx, &runnerv1.PairRequest{Code: code, Name: "Edge", System: "chromeos", Version: "1.3.0", Extension: true})
	if err != nil {
		t.Fatal(err)
	}
	mine := with(ctx, p.GetToken())
	if _, err := out.runs.Lease(mine, &runnerv1.LeaseRequest{RunnerId: "x"}); codeOf(err) != connect.CodePermissionDenied {
		t.Errorf("the extension leases a whole run: %v", err)
	}
	program := out.pair(t, srv, u)
	if _, err := ext.Next(with(ctx, program), &runnerv1.NextRequest{}); codeOf(err) != connect.CodePermissionDenied {
		t.Errorf("the program asks for steps: %v", err)
	}
	if _, err := out.devices.Leave(with(ctx, program), &runnerv1.LeaveRequest{}); err != nil {
		t.Fatal(err)
	}

	// A Greenhouse job whose form is only on a page of the employer: not for the extension, so the server takes it.
	if r, err := ext.Next(mine, &runnerv1.NextRequest{}); err != nil || r.GetRun() != "" || r.GetAgainIn().AsDuration() < 30*time.Second {
		t.Fatalf("a form it cannot open: %v, %v", r, err)
	}
	form := func(url string) {
		t.Helper()
		if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error { _, err := tx.Exec(ctx, "UPDATE jobs SET url = $1", url); return err }); err != nil {
			t.Fatal(err)
		}
	}
	form("https://careers.example.org/jobs/7?gh_jid=4242")
	if l, err := inner.Lease(with(ctx, secret), &runnerv1.LeaseRequest{RunnerId: "server"}); err != nil || l.GetRun() != nil {
		t.Fatalf("the server took what the extension can send: %v, %v", l.GetRun(), err)
	}
	if r, err := ext.Next(mine, &runnerv1.NextRequest{Paused: true}); err != nil || r.GetRun() != "" {
		t.Fatalf("paused: %v, %v", r, err)
	}
	r, err := ext.Next(mine, &runnerv1.NextRequest{})
	var step browser.FarStep
	if err != nil || r.GetRun() == "" || json.Unmarshal([]byte(r.GetStepJson()), &step) != nil || step.Do != browser.FarOpen ||
		step.URL != "https://boards.greenhouse.io/embed/job_app?for=acme&token=4242" || r.GetLast().GetCompany() != "Acme" {
		t.Fatalf("first step: %+v, %v", r, err)
	}
	if again, err := ext.Next(mine, &runnerv1.NextRequest{Run: r.GetRun()}); err != nil || again.GetStep() != r.GetStep() {
		t.Errorf("the answer got lost, asked again: %v, %v", again, err)
	}
	if _, err := ext.File(mine, &runnerv1.FileRequest{Run: r.GetRun(), Name: "../../secret"}); codeOf(err) != connect.CodeNotFound {
		t.Errorf("a file no step asks for: %v", err)
	}
	if r, err := ext.Next(mine, &runnerv1.NextRequest{}); err != nil || r.GetRun() != "" {
		t.Fatalf("the browser came back without its page: %v, %v", r, err)
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if q, err := apps.QueueItems(ctx, u); err != nil {
			t.Fatal(err)
		} else if len(q) == 1 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the application is not queued again")
		}
	}
}
