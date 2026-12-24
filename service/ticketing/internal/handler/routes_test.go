package handler_test

import (
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"

	"github.com/unedtamps/ticketbus/service/ticketing/internal/handler"
)

// TestRoutes_RegistersWithoutConflict builds the whole event router. chi panics
// when two routes collide, so this is the guard that catches a duplicated
// pattern before the service fails at startup.
func TestRoutes_RegistersWithoutConflict(t *testing.T) {
	h := handler.NewEventHandler(nil, nil)
	r := chi.NewRouter()
	require.NotPanics(t, func() {
		h.Routes(r)
	})
}
