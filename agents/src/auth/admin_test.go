package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdmin(t *testing.T) {
	const token = "separate-high-entropy-admin-secret"
	for _, test := range []struct {
		name    string
		config  string
		headers []string
		status  int
	}{
		{"disabled", "", []string{"Bearer " + token}, 401},
		{"disabled empty", "", []string{"Bearer"}, 401},
		{"missing", token, nil, 401},
		{"invalid", token, []string{"Bearer wrong"}, 401},
		{"wrong scheme", token, []string{"Basic " + token}, 401},
		{"extra fields", token, []string{"Bearer " + token + " extra"}, 401},
		{"duplicate", token, []string{"Bearer " + token, "Bearer " + token}, 401},
		{"comma joined", token, []string{"Bearer " + token + ", Bearer " + token}, 401},
		{"valid", token, []string{"Bearer " + token}, 204},
		{"case insensitive", token, []string{"bEaReR " + token}, 204},
		{"case sensitive token", token, []string{"Bearer " + strings.ToUpper(token)}, 401},
	} {
		t.Run(test.name, func(t *testing.T) {
			handler := Admin(test.config)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			}))
			r := httptest.NewRequest(http.MethodPost, "/?token="+token, strings.NewReader(`{"token":"`+token+`"}`))
			for _, header := range test.headers {
				r.Header.Add("Authorization", header)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != test.status {
				t.Fatalf("status = %d, want %d", w.Code, test.status)
			}
			if test.status == 401 && (w.Body.String() != "{\"error\":\"invalid admin credential\"}\n" || w.Header().Get("Content-Type") != "application/json") {
				t.Fatalf("unexpected authentication error: %s", w.Body.String())
			}
		})
	}
}
