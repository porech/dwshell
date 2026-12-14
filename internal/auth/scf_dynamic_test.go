package auth

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func scfFixture(field string, indexes []int) string {
	var b strings.Builder
	fmt.Fprintf(&b, `getSCF:function(){return(function(prm){var sectk=prm["token"];var l=sectk.length;var %s="";`, field)
	for _, n := range indexes {
		fmt.Fprintf(&b, `%s+=sectk[%d%%l];`, field, n)
	}
	fmt.Fprintf(&b, `prm["%s"]=%s;})}`, field, field)
	return b.String()
}

func TestSCFRotations(t *testing.T) {
	for _, tc := range []struct {
		field   string
		indexes []int
		want    string
	}{
		{"GdkL56dgJFxeT1ABs", []int{41, 23, 15, 71, 35, 86, 17, 8, 31, 21, 2, 12, 26, 9, 24, 6, 11, 5, 18, 13, 9, 11}, "97f73618f52ca986b52d9b"},
		{"c5d6uQN2TRf1tYB25Y24", []int{86, 17, 4, 23, 15, 18, 13, 9, 7, 21, 71, 35, 8, 31, 6, 11, 5, 2, 12, 26, 9, 24, 4}, "6147f2d975738f6b52ca984"},
		{"hZ33G4q7ql2wQr4cTs3120p", []int{1, 9, 24, 6, 11, 18, 13, 9, 26, 7, 84, 2, 12, 35, 23, 15, 71, 41, 21, 86, 17, 8}, "1986b2d9a742c37f795618"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			p, err := parseSCF([]byte(scfFixture(tc.field, tc.indexes)))
			if err != nil {
				t.Fatal(err)
			}
			if p.field != tc.field || len(p.BundleSHA256) != 64 || p.checksum(strings.Repeat("0123456789abcdef", 8)) != tc.want {
				t.Fatalf("bad protocol or independent checksum: %q", p.checksum(strings.Repeat("0123456789abcdef", 8)))
			}
			if p.checksum("") != "" {
				t.Fatal("empty token")
			}
		})
	}
}

func TestSCFRejectsUnknownCode(t *testing.T) {
	good := scfFixture("syntheticField", []int{1, 9, 24})
	for _, s := range []string{
		"", good + good,
		strings.Replace(good, "var l=sectk.length;", "var l=sectk.length;fetch('https://evil.invalid');", 1),
		strings.Replace(good, "[9%l]", "[call()%l]", 1),
		strings.Replace(good, "syntheticField+=sectk[9%l];", "other+=sectk[9%l];", 1),
		strings.Replace(good, "[9%l]", "[-1%l]", 1),
		strings.Replace(good, "[9%l]", "[1000001%l]", 1),
		scfFixture("token", []int{1}), scfFixture("prm", []int{1}),
		scfFixture("syntheticField", make([]int, 129)), scfFixture("syntheticField", nil),
		strings.Replace(good, "prm[\"syntheticField\"]=syntheticField;", "prm[\"different\"]=syntheticField;", 1),
	} {
		if _, err := parseSCF([]byte(s)); err == nil {
			t.Fatal("unknown code accepted")
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(r *http.Request, status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header), Request: r}
}
func loginFixture(base string) string {
	b, _ := json.Marshal(map[string]any{"distrId": 70, "baseUrl": base, "requestUrl": base, "cryptAlgorithmAccept": []any{map[string]any{"importKey": map[string]any{"keyData": "synthetic-server-public-key"}}}})
	return "dwsInitDecodeHex('" + hex.EncodeToString(b) + "')"
}

func TestFetchLoginConfigDiscoversEveryRotation(t *testing.T) {
	version := 32
	field := "firstField"
	gets := 0
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.URL.Host != "access.dwservice.net" || r.Header.Get("Cache-Control") != "no-cache" {
			t.Fatal("unexpected request")
		}
		gets++
		switch r.URL.Path {
		case "/login.dw":
			return response(r, 200, loginFixture("https://access.dwservice.net/")), nil
		case "/app/distr/70/config.json":
			return response(r, 200, fmt.Sprintf(`{"versions":{"packages/dws/access":%d}}`, version)), nil
		case fmt.Sprintf("/app/packages/dws/access/%d/main.js", version):
			return response(r, 200, scfFixture(field, []int{1, 4})), nil
		}
		t.Fatal("hardcoded version path")
		return nil, nil
	})}
	for _, f := range []string{"firstField", "rotatedField"} {
		field = f
		cfg, err := FetchLoginConfig(context.Background(), client)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.SCF.field != f || cfg.SCF.checksum("0123456789") != "14" {
			t.Fatal("stale SCF")
		}
		version++
	}
	if gets != 6 {
		t.Fatalf("requests %d", gets)
	}
}

func TestMetadataBoundaries(t *testing.T) {
	for _, target := range []string{"http://access.dwservice.net/", "https://access.dwservice.net.evil.invalid/", "https://user@access.dwservice.net/", "https://access.dwservice.net:444/", "https://evil.invalid/"} {
		c := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) { t.Fatal("untrusted request sent"); return nil, nil })}
		if _, err := fetchPublic(context.Background(), c, target, 4); err == nil {
			t.Fatal("untrusted URL accepted")
		}
	}
	for _, tc := range []struct {
		status int
		body   string
	}{{500, "sensitive body"}, {200, "12345"}} {
		c := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) { return response(r, tc.status, tc.body), nil })}
		_, err := fetchPublic(context.Background(), c, LoginPageURL, 4)
		if err == nil || strings.Contains(err.Error(), tc.body) {
			t.Fatal("missing error or leaked response")
		}
	}
	c := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		res := response(r, 302, "")
		res.Header.Set("Location", "https://evil.invalid/")
		return res, nil
	})}
	if _, err := fetchPublic(context.Background(), c, LoginPageURL, 100); err == nil {
		t.Fatal("redirect accepted")
	}
}

func TestDiscoveryFailsBeforeCredentials(t *testing.T) {
	for _, mode := range []string{"badOrigin", "badVersion", "badGrammar", "badJSON"} {
		c := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.Method != "GET" {
				t.Fatal("credential POST on discovery failure")
			}
			if r.URL.Path == "/login.dw" {
				base := "https://access.dwservice.net/"
				if mode == "badOrigin" {
					base = "https://evil.invalid/"
				}
				return response(r, 200, loginFixture(base)), nil
			}
			if strings.HasSuffix(r.URL.Path, "config.json") {
				body := `{"versions":{"packages/dws/access":32}}`
				if mode == "badVersion" {
					body = `{"versions":{"packages/dws/access":"../escape"}}`
				}
				if mode == "badJSON" {
					body = "not-json"
				}
				return response(r, 200, body), nil
			}
			return response(r, 200, "unsupported script"), nil
		})}
		_, err := FetchLoginConfig(context.Background(), c)
		var pe *ProtocolError
		if !errors.As(err, &pe) {
			t.Fatal("missing protocol error")
		}
	}
}

func TestInvalidTokenDoesNotReplayOrLeak(t *testing.T) {
	calls := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		fmt.Fprint(w, `{"status":"error","message":"#INVALIDTOKEN"}`)
	}))
	defer s.Close()
	cfg := &LoginConfig{RequestURL: s.URL + "/", SCF: &SCFProtocol{field: "testField", indexes: []int{1}}}
	_, err := postAuth(context.Background(), s.Client(), cfg, "device", "user", "sensitive-token", nil)
	var pe *ProtocolError
	if !errors.As(err, &pe) || calls != 1 || strings.Contains(err.Error(), "sensitive-token") {
		t.Fatal("protocol misclassified, replayed or leaked")
	}
}

func TestAuthBoundaries(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
	}{{500, "sensitive-error-body"}, {200, "sensitive-invalid-json"}, {200, strings.Repeat("x", (1<<20)+1)}} {
		c := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) { return response(r, tc.status, tc.body), nil })}
		cfg := &LoginConfig{RequestURL: "https://access.dwservice.net/", SCF: &SCFProtocol{field: "testField", indexes: []int{1}}}
		_, err := postAuth(context.Background(), c, cfg, "device", "user", "private-token", nil)
		var pe *ProtocolError
		if !errors.As(err, &pe) || strings.Contains(err.Error(), "private-token") || strings.Contains(err.Error(), "sensitive-") {
			t.Fatal("auth body leaked or missing typed error")
		}
	}
	calls := 0
	c := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		res := response(r, 307, "")
		res.Header.Set("Location", "https://evil.invalid/")
		return res, nil
	})}
	cfg := &LoginConfig{RequestURL: "https://access.dwservice.net/", SCF: &SCFProtocol{field: "testField", indexes: []int{1}}}
	if _, err := postAuth(context.Background(), c, cfg, "device", "user", "private-token", nil); err == nil || calls != 1 {
		t.Fatal("credential POST followed external redirect")
	}
	calls = 0
	cfg.SCF = nil
	if _, err := postAuth(context.Background(), c, cfg, "device", "user", "private-token", nil); err == nil || calls != 0 {
		t.Fatal("credential POST without metadata")
	}
}

func TestCancelledMetadata(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) { return nil, r.Context().Err() })}
	if _, err := fetchPublic(ctx, c, LoginPageURL, 100); err == nil {
		t.Fatal("cancelled request succeeded")
	}
}

func FuzzSCFParser(f *testing.F) {
	f.Add(scfFixture("syntheticField", []int{1, 2, 86}))
	f.Add("getSCF:function(){return eval('untrusted')}")
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 2<<20 {
			t.Skip()
		}
		p, err := parseSCF([]byte(s))
		if err == nil {
			if p.field == "" || len(p.indexes) == 0 || len(p.indexes) > 128 {
				t.Fatal("invalid parsed protocol")
			}
			p.checksum("test")
		}
	})
}
