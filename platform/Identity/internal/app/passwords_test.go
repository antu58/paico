package app

import (
	"net/http"
	"testing"
)

func TestPasswordRoutesAreNotExposed(t *testing.T) {
	_, server, _ := newTestServer(t, Config{})

	for _, test := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/login/password"},
		{http.MethodPost, "/register/password"},
		{http.MethodPut, "/api/me/password"},
		{http.MethodPut, "/admin/users/user/password"},
	} {
		request, err := http.NewRequest(test.method, server.URL+test.path, nil)
		if err != nil {
			t.Fatalf("create %s %s: %v", test.method, test.path, err)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatalf("%s %s: %v", test.method, test.path, err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("%s %s status = %d, want %d", test.method, test.path, response.StatusCode, http.StatusMethodNotAllowed)
		}
	}
}
