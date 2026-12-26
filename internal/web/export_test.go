package web

import (
	"net/http"

	"github.com/1xxn/getafjob/internal/identity"
)

// ConsoleRoute shows the tests what is registered for the console.
type ConsoleRoute struct {
	Pattern, Code string
	Support       bool
}

// ConsoleRoutes lists the routes of the console.
func (s *Server) ConsoleRoutes() (out []ConsoleRoute) {
	for _, o := range s.consoleRoutes() {
		out = append(out, ConsoleRoute{o.pattern, o.code, o.role == identity.RoleSupport})
	}
	return out
}

// Operate registers a route the way the console does.
func (s *Server) Operate(mux *http.ServeMux, pattern, code string) {
	s.operate(mux, operatorRoute{pattern: pattern, code: code, handle: s.notFound})
}
