package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// ProtocolError means the public web-client contract could not be understood.
// It is not evidence that the user's credentials expired. Never log response
// bodies, encrypted tokens or the login configuration in these errors.
type ProtocolError struct{ Reason string }

func (e *ProtocolError) Error() string { return "DWService auth protocol: " + e.Reason }

// SCFProtocol is data, not executable JavaScript. One instance belongs to a
// freshly fetched LoginConfig and is reused for every step of that login.
type SCFProtocol struct {
	field        string
	indexes      []int
	BundleSHA256 string
}

func (p *SCFProtocol) checksum(token string) string {
	if token == "" {
		return ""
	}
	b := make([]byte, len(p.indexes))
	for i, n := range p.indexes {
		b[i] = token[n%len(token)]
	}
	return string(b)
}

var spaceRE = regexp.MustCompile(`\s+`)
var scfMethodRE = regexp.MustCompile(`getSCF:function\(\)\{return\(function\(prm\)\{([^{}]+)\}\)\}`)
var scfBodyRE = regexp.MustCompile(`^varsectk=prm\["token"\];varl=sectk.length;var([A-Za-z_$][A-Za-z0-9_$]{0,127})="";(.+)prm\["([A-Za-z0-9_]{1,128})"\]=([A-Za-z_$][A-Za-z0-9_$]{0,127});$`)
var scfTermRE = regexp.MustCompile(`^([A-Za-z_$][A-Za-z0-9_$]{0,127})\+=sectk\[([0-9]{1,7})%l\];`)
var digitsRE = regexp.MustCompile(`^[0-9]{1,10}$`)

// parseSCF accepts ONLY the known concatenation grammar, including the complete
// function body. Unknown expressions, extra statements and ambiguous methods
// fail closed. No JS interpreter, eval, browser or downloaded code is executed.
func parseSCF(bundle []byte) (*SCFProtocol, error) {
	s := spaceRE.ReplaceAllString(string(bundle), "")
	methods := scfMethodRE.FindAllStringSubmatch(s, -1)
	if len(methods) != 1 || strings.Count(s, "getSCF:function(") != 1 {
		return nil, &ProtocolError{"missing or ambiguous SCF function"}
	}
	m := scfBodyRE.FindStringSubmatch(methods[0][1])
	if len(methods[0][1]) > 20000 {
		return nil, &ProtocolError{"SCF function too large"}
	}
	if m == nil || m[1] != m[4] || m[1] != m[3] || m[3] == "token" || m[3] == "type" || m[3] == "step" || m[1] == "sectk" || m[1] == "l" || m[1] == "prm" {
		return nil, &ProtocolError{"unsupported SCF grammar"}
	}
	p := &SCFProtocol{field: m[3]}
	rest := m[2]
	for rest != "" {
		term := scfTermRE.FindStringSubmatch(rest)
		if term == nil || term[1] != m[1] || len(p.indexes) >= 128 {
			return nil, &ProtocolError{"unsupported SCF terms"}
		}
		n, err := strconv.Atoi(term[2])
		if err != nil || n > 1000000 {
			return nil, &ProtocolError{"SCF index out of bounds"}
		}
		p.indexes = append(p.indexes, n)
		rest = rest[len(term[0]):]
	}
	if len(p.indexes) == 0 {
		return nil, &ProtocolError{"empty SCF sequence"}
	}
	h := sha256.Sum256(bundle)
	p.BundleSHA256 = hex.EncodeToString(h[:])
	return p, nil
}

func officialURL(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Scheme == "https" && u.Host == "access.dwservice.net" && u.User == nil && u.Fragment == ""
}

// Public metadata must stay on the reviewed HTTPS origin, including redirects.
// Copy the client instead of mutating its transport, cookie jar or policy.
func fetchPublic(ctx context.Context, client *http.Client, target string, limit int64) ([]byte, error) {
	if !officialURL(target) {
		return nil, &ProtocolError{"untrusted metadata origin"}
	}
	c := officialClient(client)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, &ProtocolError{"invalid metadata URL"}
	}
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := c.Do(req)
	if err != nil {
		return nil, &ProtocolError{"metadata request failed"}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &ProtocolError{fmt.Sprintf("metadata HTTP %d", resp.StatusCode)}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, &ProtocolError{"metadata read failed"}
	}
	if int64(len(body)) > limit {
		return nil, &ProtocolError{"metadata too large"}
	}
	return body, nil
}

func metadataNumber(raw json.RawMessage) (string, error) {
	v := strings.Trim(string(raw), `"`)
	if !digitsRE.MatchString(v) {
		return "", &ProtocolError{"missing or invalid distribution version"}
	}
	return v, nil
}

func fetchSCF(ctx context.Context, client *http.Client, distr json.RawMessage) (*SCFProtocol, error) {
	id, err := metadataNumber(distr)
	if err != nil {
		return nil, err
	}
	b, err := fetchPublic(ctx, client, "https://access.dwservice.net/app/distr/"+id+"/config.json", 1<<20)
	if err != nil {
		return nil, err
	}
	var d struct {
		Versions map[string]json.RawMessage `json:"versions"`
	}
	if json.Unmarshal(b, &d) != nil {
		return nil, &ProtocolError{"invalid distribution JSON"}
	}
	version, err := metadataNumber(d.Versions["packages/dws/access"])
	if err != nil {
		return nil, err
	}
	b, err = fetchPublic(ctx, client, "https://access.dwservice.net/app/packages/dws/access/"+version+"/main.js", 2<<20)
	if err != nil {
		return nil, err
	}
	return parseSCF(b)
}

// Redirect checks apply to metadata and credential-bearing auth POSTs alike.
func officialClient(client *http.Client) *http.Client {
	c := *client
	c.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !officialURL(r.URL.String()) {
			return &ProtocolError{"untrusted or excessive metadata redirect"}
		}
		if client.CheckRedirect != nil {
			return client.CheckRedirect(r, via)
		}
		return nil
	}
	return &c
}
