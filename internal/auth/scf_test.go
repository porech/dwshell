package auth

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestPostAuthCurrentSCFProtocol(t *testing.T) {
	// Independent golden values from the official access/32 getSCF() routine.
	// The long token exercises the actual indexes, not just indexes modulo 10.
	const field = "c5d6uQN2TRf1tYB25Y24"
	const checksum = "6147f2d975738f6b52ca984"
	token := strings.Repeat("0123456789abcdef", 8)
	forms := make(chan url.Values, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/authentication.dw" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		forms <- r.PostForm
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"status":"password"}`)
	}))
	defer server.Close()

	cfg := &LoginConfig{RequestURL: server.URL + "/"}
	response, err := postAuth(context.Background(), server.Client(), cfg,
		"login", "user", token, scf(token), nil)
	if err != nil {
		t.Fatal(err)
	}
	if response["status"] != "password" {
		t.Fatalf("unexpected response: %v", response["status"])
	}
	form := <-forms
	if got := form.Get(field); got != checksum {
		t.Errorf("current SCF field = %q, want %q", got, checksum)
	}
	if form.Has("AdgJklfeT1rtA") || form.Has("GdkL56dgJFxeT1ABs") {
		t.Error("request still includes the obsolete SCF field")
	}
	if form.Get("type") != "login" || form.Get("step") != "user" || form.Get("token") != token {
		t.Error("SCF update changed the authentication form payload")
	}
}
