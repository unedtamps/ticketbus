package handler_test

import (
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"

	"github.com/unedtamps/ticketbus/service/ticketing/internal/handler"
)

func TestRoutes_RegistersWithoutConflict(t *testing.T) {
	h := handler.NewEventHandler(nil, nil)
	r := chi.NewRouter()
	require.NotPanics(t, func() {
		h.Routes(r)
	})
}
