package server

import (
	"errors"
	"net/http"
)

var ErrNotImplemented = errors.New("server: not implemented")

// Config configures the HTTP server.
type Config struct {
	ControlPath string // path to control.sqlite
	OrgsDir     string // directory holding <org_id>.sqlite files
	DevMode     bool   // log login codes instead of mailing them
	PublicURL   string // external base URL, used for links
}

// New builds the HTTP handler: /api routes, /ui static bundle, and session auth.
func New(cfg Config) (http.Handler, error) {
	return nil, ErrNotImplemented
}
