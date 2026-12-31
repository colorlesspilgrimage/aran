package server

import (
	"errors"
	"net/http"

	"github.com/colorlesspilgrimage/aran/internal/payments"
)

// failPaymentsErr maps Stripe client errors to the API's payments error
// envelope.
func (s *Server) failPaymentsErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, payments.ErrNotConfigured):
		writeError(w, http.StatusBadRequest, "stripe_not_configured", "Stripe is not configured for this organization")
	case errors.Is(err, payments.ErrNotImplemented):
		writeError(w, http.StatusNotImplemented, "not_implemented", "payments are not implemented")
	default:
		s.fail(w, err)
	}
}
