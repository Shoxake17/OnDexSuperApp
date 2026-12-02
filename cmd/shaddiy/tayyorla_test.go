package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"chustapp/internal/modules/identity/mfa"
	"chustapp/internal/tools/shaddiy"
)

// Admin oqimi: password_set -> totp_enroll -> sessiya; parol va kalit
// akkauntga yoziladi, TOTP tasdiqi to'g'ri kod bilan.
func TestSecondFactorPasswordSetThenEnroll(t *testing.T) {
	secret, err := mfa.GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	var setPwd string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v2/auth/mfa/password", func(w http.ResponseWriter, r *http.Request) {
		var b map[string]string
		_ = json.NewDecoder(r.Body).Decode(&b)
		if b["password"] == "" || b["password"] != b["password_confirm"] {
			http.Error(w, `{"error":"parol"}`, http.StatusBadRequest)
			return
		}
		setPwd = b["password"]
		_, _ = w.Write([]byte(`{"mfa_required":true,"mfa_token":"t2","method":"totp_enroll"}`))
	})
	mux.HandleFunc("POST /v2/auth/mfa/totp/enroll", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"secret": secret})
	})
	mux.HandleFunc("POST /v2/auth/mfa/totp/confirm", func(w http.ResponseWriter, r *http.Request) {
		var b map[string]string
		_ = json.NewDecoder(r.Body).Decode(&b)
		if _, ok := mfa.Validate(secret, b["code"], time.Now()); !ok {
			http.Error(w, `{"error":"kod"}`, http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"tokens":{"access_token":"sessiya"},"recovery_codes":["a"]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	a := &qaAPI{ctx: context.Background(), base: srv.URL, http: srv.Client()}
	acc := shaddiy.Account{Phone: "+998000000105"}
	// Birinchi javob — server shaklida (tekis).
	o := &outcome{}
	if err := json.Unmarshal([]byte(`{"mfa_required":true,"mfa_token":"t1","method":"password_set"}`), o); err != nil {
		t.Fatal(err)
	}
	tok, err := a.secondFactor(o, &acc)
	if err != nil || tok != "sessiya" {
		t.Fatalf("%q %v", tok, err)
	}
	if acc.Password == "" || acc.Password != setPwd || acc.TOTPSecret != secret {
		t.Fatal("parol/kalit akkauntga yozilmadi")
	}
}
