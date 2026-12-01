package main

import (
	"net"
	"net/http"
	"testing"
)

// FF-20: `/api -healthcheck` 200 da 0, aks holda (javob yo'q yoki 200
// emas) 1 qaytarishi shart - Docker shunga qarab healthy/unhealthy deydi.
func TestSelfHealthcheck(t *testing.T) {
	old := listenAddr
	t.Cleanup(func() { listenAddr = old })

	serve := func(code int) string {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/healthz" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(code)
		})}
		go func() { _ = srv.Serve(ln) }()
		t.Cleanup(func() { _ = srv.Close() })
		return ln.Addr().String()
	}

	listenAddr = serve(http.StatusOK)
	if got := selfHealthcheck(); got != 0 {
		t.Fatalf("200 da 0 kutilgan, keldi %d", got)
	}
	listenAddr = serve(http.StatusServiceUnavailable)
	if got := selfHealthcheck(); got != 1 {
		t.Fatalf("503 da 1 kutilgan, keldi %d", got)
	}
	listenAddr = "127.0.0.1:1" // hech kim tinglamaydi
	if got := selfHealthcheck(); got != 1 {
		t.Fatalf("javobsiz 1 kutilgan, keldi %d", got)
	}
}
