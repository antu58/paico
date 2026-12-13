package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPersonalAvatarRoutesAreNotExposed(t *testing.T) {
	routes := (&App{}).Routes()
	for method, want := range map[string]int{
		http.MethodGet: http.StatusNotFound,
		http.MethodPut: http.StatusMethodNotAllowed,
	} {
		response := httptest.NewRecorder()
		routes.ServeHTTP(response, httptest.NewRequest(method, "/api/me/avatar", nil))
		if response.Code != want {
			t.Errorf("%s /api/me/avatar status = %d, want %d", method, response.Code, want)
		}
	}
}
