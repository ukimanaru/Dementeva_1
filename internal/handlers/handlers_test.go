package handlers

import (
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDateValidation(t *testing.T) {
	for _, tc := range []struct {
		from, to string
		want     bool
	}{
		{"", "", true}, {"2026-02-28", "2026-03-01", true}, {"2026-02-30", "", false}, {"2026-03-01", "2026-02-01", false},
	} {
		if got := validPeriod(tc.from, tc.to); got != tc.want {
			t.Errorf("%+v: got %v", tc, got)
		}
	}
}
func TestRecovery(t *testing.T) {
	a := &App{secret: []byte("test-secret"), templates: map[string]*template.Template{"500": template.Must(template.New("layout.html").Parse("500 — Ошибка сервера"))}}
	h := a.logging(a.recovery(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/panic" {
			panic("test panic")
		}
		w.Write([]byte("pong"))
	})))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/panic", nil))
	if rec.Code != 500 || !strings.Contains(rec.Body.String(), "Ошибка сервера") {
		t.Fatalf("expected 500, got %d %q", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/ping", nil))
	if rec.Code != 200 || rec.Body.String() != "pong" {
		t.Fatal("server did not recover")
	}
}
