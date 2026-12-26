package web

import (
	"context"

	"github.com/1xxn/getafjob/internal/legal"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/web/views"
)

// What the operator switches while the service runs, read for each request (operator.Service keeps it for seconds).
// Without the service (tests of single pages) the fields of Server hold.

// current returns what is in force; a database that does not answer leaves what was in force before.
func (s *Server) current(ctx context.Context) operator.Settings {
	x, err := s.Operator.Settings(ctx)
	if err != nil && !isCanceled(err) {
		s.Logger.WarnContext(ctx, "settings not read", "err", err)
	}
	return x
}

// features are the optional parts that are switched on.
func (s *Server) features(ctx context.Context) views.Features {
	f := s.Features
	if s.Operator != nil {
		on := s.current(ctx).Features
		f.Extension, f.HomeRunner, f.Ntfy = on[operator.FeatureExtension], on[operator.FeatureHomeRunner], on[operator.FeatureNtfy]
		f.Mailbox, f.EasyApply = on[operator.FeatureMailbox], on[operator.FeatureEasyApply]
	}
	return f
}

// signUp is how a visitor gets an account right now: closed, waitlist or open.
func (s *Server) signUp(ctx context.Context) string {
	if s.Operator == nil {
		return s.Public.SignUp
	}
	way, err := s.Operator.SignUpNow(ctx)
	if err != nil && !isCanceled(err) {
		s.Logger.WarnContext(ctx, "sign-up not checked", "err", err)
	}
	return way
}

// takes reports whether visitors can sign up or join the waitlist.
func (s *Server) takes(ctx context.Context) bool {
	way := s.signUp(ctx)
	return way == operator.SignUpOpen || way == operator.SignUpWaitlist
}

// legal are the facts behind the legal texts.
func (s *Server) legal(ctx context.Context) legal.Facts {
	if s.Public.Facts == nil {
		return s.Public.Legal
	}
	return s.Public.Facts(ctx)
}
