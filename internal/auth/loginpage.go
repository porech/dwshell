package auth

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// LoginPageURL is the entry point served by DWService.
const LoginPageURL = "https://access.dwservice.net/login.dw"

// LoginConfig holds the values dwshell needs from the login page. The server's
// ECDH public key rotates, so this must be fetched live before each login.
type LoginConfig struct {
	SCF          *SCFProtocol
	DistrID      json.RawMessage
	ServerKeyB64 string // cryptAlgorithmAccept[0].importKey.keyData (SPKI, P-256)
	BaseURL      string // e.g. https://access.dwservice.net/
	RequestURL   string // authentication endpoint base
}

// AuthURL returns the authentication.dw endpoint.
func (c *LoginConfig) AuthURL() string {
	base := c.RequestURL
	if base == "" {
		base = c.BaseURL
	}
	return base + "authentication.dw"
}

// hexBlobRe matches the hex-encoded config blob passed to dwsInitDecodeHex() in
// loadConfiguration(); it decodes to the JSON that seeds dwsConfig.
var hexBlobRe = regexp.MustCompile(`dwsInitDecodeHex\(\s*((?:'[0-9a-f]+'|"[0-9a-f]+")(?:\s*\+\s*(?:'[0-9a-f]+'|"[0-9a-f]+"))*)\s*\)`)
var hexPartRe = regexp.MustCompile(`['"]([0-9a-f]+)['"]`)

type rawLoginConfig struct {
	DistrID              json.RawMessage `json:"distrId"`
	BaseURL              string          `json:"baseUrl"`
	RequestURL           string          `json:"requestUrl"`
	CryptAlgorithmAccept []struct {
		ImportKey struct {
			KeyData string `json:"keyData"`
		} `json:"importKey"`
	} `json:"cryptAlgorithmAccept"`
}

// FetchLoginConfig loads the login page and extracts the crypto config.
func FetchLoginConfig(ctx context.Context, client *http.Client) (*LoginConfig, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	body, err := fetchPublic(ctx, client, LoginPageURL+"?localeid=en", 1<<20)
	if err != nil {
		return nil, err
	}
	cfg, err := parseLoginConfig(body)
	if err != nil {
		return nil, &ProtocolError{"invalid login configuration"}
	}
	if !officialURL(cfg.BaseURL) || !officialURL(cfg.AuthURL()) {
		return nil, &ProtocolError{"untrusted authentication origin"}
	}
	cfg.SCF, err = fetchSCF(ctx, client, cfg.DistrID)
	if err != nil {
		return nil, err
	}
	return cfg, nil
}

func parseLoginConfig(html []byte) (*LoginConfig, error) {
	m := hexBlobRe.FindSubmatch(html)
	if m == nil {
		return nil, fmt.Errorf("login config blob not found on page")
	}
	// Accept only literal hex strings joined with '+', never evaluate JavaScript.
	var encoded strings.Builder
	for _, part := range hexPartRe.FindAllSubmatch(m[1], -1) {
		encoded.Write(part[1])
	}
	if encoded.Len() < 200 {
		return nil, fmt.Errorf("login config blob too short")
	}
	raw, err := hex.DecodeString(encoded.String())
	if err != nil {
		return nil, fmt.Errorf("decode config hex: %w", err)
	}
	var rc rawLoginConfig
	if err := json.Unmarshal(raw, &rc); err != nil {
		return nil, fmt.Errorf("parse config json: %w", err)
	}
	if len(rc.CryptAlgorithmAccept) == 0 || rc.CryptAlgorithmAccept[0].ImportKey.KeyData == "" {
		return nil, fmt.Errorf("server crypto key not present in config")
	}
	return &LoginConfig{
		DistrID:      rc.DistrID,
		ServerKeyB64: rc.CryptAlgorithmAccept[0].ImportKey.KeyData,
		BaseURL:      rc.BaseURL,
		RequestURL:   rc.RequestURL,
	}, nil
}
