package gateway

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/1xxn/getafjob/internal/application"
	runnerv1 "github.com/1xxn/getafjob/internal/gen/proto/runner/v1"
	"github.com/1xxn/getafjob/internal/gen/proto/runner/v1/runnerv1connect"
	"github.com/1xxn/getafjob/internal/platform/httpx"
)

// PublicPaths are where Public has to be mounted.
var PublicPaths = []string{"/" + runnerv1connect.RunnerServiceName + "/", "/" + runnerv1connect.DeviceServiceName + "/"}

const (
	reportEvery = 30 * time.Second
	// smallCall is what a call without the token of a run may bring; screenshots and frames are larger.
	smallCall = 64 << 10
)

type publicKey struct{}

func public(ctx context.Context) bool { on, _ := ctx.Value(publicKey{}).(bool); return on }

// Public serves the users' own computers over the public address. The secret of the server's runners opens nothing here.
func (s *Server) Public() http.Handler {
	mux := http.NewServeMux()
	srv := connect.NewServer()
	runnerv1connect.RegisterRunnerServiceHandler(srv, s)
	runnerv1connect.RegisterDeviceServiceHandler(srv, deviceService{s})
	connecthttp.Mount(mux, srv, connecthttp.WithReadMaxBytes(MaxMessage))
	pairs := httpx.NewLimiter(6*time.Second, 10)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Devices == nil || s.DevicesOn == nil || !s.DevicesOn(r.Context()) {
			http.NotFound(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/Pair") && !pairs.Allow(httpx.ClientIP(r), time.Now()) {
			http.Error(w, "too many tries", http.StatusTooManyRequests)
			return
		}
		if r.ContentLength < 0 || r.ContentLength > smallCall {
			tok, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if _, err := s.granted(r.Context(), tok); err != nil {
				r.Body = http.MaxBytesReader(w, r.Body, smallCall)
			}
		}
		mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), publicKey{}, true)))
	})
}

// device returns the device of a token.
func (s *Server) device(ctx context.Context, token string) (*application.Device, error) {
	d, err := s.Devices.ByToken(ctx, token)
	if errors.Is(err, application.ErrNoDevice) {
		return nil, connect.NewError(connect.CodeUnauthenticated, "this computer is not connected")
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

type deviceService struct{ s *Server }

var _ runnerv1connect.DeviceServiceHandler = deviceService{}

// Pair implements the service.
func (x deviceService) Pair(ctx context.Context, req *runnerv1.PairRequest) (*runnerv1.PairResponse, error) {
	_, token, err := x.s.Devices.Pair(ctx, req.GetCode(), application.Device{Name: req.GetName(), System: req.GetSystem(), Version: req.GetVersion()})
	switch {
	case errors.Is(err, application.ErrDeviceCode):
		return nil, connect.NewError(connect.CodeNotFound, err.Error())
	case errors.Is(err, application.ErrDeviceLimit):
		return nil, connect.NewError(connect.CodeResourceExhausted, err.Error())
	case errors.Is(err, application.ErrInvalidSettings):
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
	case token == "":
		return nil, err
	case err != nil: // it is connected; what waited goes on with the next round
		x.s.Logger.WarnContext(ctx, "applications that waited for a computer", "err", err)
	}
	return &runnerv1.PairResponse{Token: token}, nil
}

func (x deviceService) who(ctx context.Context) (*application.Device, error) {
	return x.s.device(ctx, callToken(ctx))
}

// Report implements the service.
func (x deviceService) Report(ctx context.Context, req *runnerv1.ReportRequest) (*runnerv1.ReportResponse, error) {
	d, err := x.who(ctx)
	if err != nil {
		return nil, err
	}
	last, err := x.s.Devices.Report(ctx, *d, req.GetVersion(), req.GetPaused())
	if err != nil {
		return nil, err
	}
	out := &runnerv1.ReportResponse{AgainIn: durationpb.New(reportEvery)}
	if last != nil {
		out.Last = &runnerv1.DeviceWork{Title: last.Title, Company: last.Company, State: string(last.State),
			At: timestamppb.New(last.At), Running: last.Running}
	}
	return out, nil
}

// Leave implements the service.
func (x deviceService) Leave(ctx context.Context, _ *runnerv1.LeaveRequest) (*runnerv1.LeaveResponse, error) {
	d, err := x.who(ctx)
	if err != nil {
		return nil, err
	}
	return &runnerv1.LeaveResponse{}, x.s.Devices.Remove(ctx, d.UserID, d.ID)
}
