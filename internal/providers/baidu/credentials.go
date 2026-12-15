package baidu

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/transport"
	"github.com/baidubce/bce-sdk-go/auth"
	bhttp "github.com/baidubce/bce-sdk-go/http"
)

type identity struct {
	AccessKeyID string    `json:"accessKeyId"`
	Secret      string    `json:"secretAccessKey"`
	Token       string    `json:"sessionToken"`
	Expiration  time.Time `json:"expiration"`
}

func baseCredentials(a config.Account) (identity, error) {
	var c identity
	if a.CredentialFile != "" {
		b, e := config.ReadSecretFile(a.CredentialFile)
		if e != nil {
			return c, e
		}
		if json.Unmarshal(b, &c) != nil {
			return c, errors.New("invalid credential file")
		}
	} else {
		c = identity{AccessKeyID: os.Getenv(a.AKEnv), Secret: os.Getenv(a.SKEnv), Token: os.Getenv(a.TokenEnv)}
	}
	if c.AccessKeyID == "" || c.Secret == "" || (!c.Expiration.IsZero() && !c.Expiration.After(time.Now())) {
		return c, errors.New("cloud credentials missing or expired")
	}
	return c, nil
}

func signed(ctx context.Context, endpoint, path string, params map[string]string, body []byte, c identity) (*http.Request, error) {
	u, e := url.Parse(endpoint)
	if e != nil {
		return nil, e
	}
	var r bhttp.Request
	r.SetMethod("POST")
	r.SetUri(path)
	r.SetParams(params)
	now := time.Now().UTC()
	r.SetHeaders(map[string]string{"Host": u.Host, "x-bce-date": now.Format(time.RFC3339), "Content-Type": "application/json"})
	cred := auth.BceCredentials{AccessKeyId: c.AccessKeyID, SecretAccessKey: c.Secret, SessionToken: c.Token}
	signer := auth.BceV1Signer{}
	signer.Sign(&r, &cred, &auth.SignOptions{Timestamp: now.Unix(), ExpireSeconds: 1800, HeadersToSign: auth.DEFAULT_HEADERS_TO_SIGN})
	q := url.Values{}
	for k, v := range params {
		q.Set(k, v)
	}
	req, e := http.NewRequestWithContext(ctx, "POST", endpoint+path+"?"+q.Encode(), bytes.NewReader(body))
	if e != nil {
		return nil, e
	}
	for k, v := range r.Headers() {
		if !strings.EqualFold(k, "Host") {
			req.Header.Set(k, v)
		}
	}
	return req, nil
}

func (b *BCM) credentials(ctx context.Context, a config.Account) (identity, error) {
	if a.Role == "" {
		return baseCredentials(a)
	}
	b.credMu.Lock()
	defer b.credMu.Unlock()
	if c := b.creds[a.ID]; c.Expiration.After(time.Now().Add(2 * time.Minute)) {
		return c, nil
	}
	c, e := baseCredentials(a)
	if e != nil {
		return c, e
	}
	// role format: BCE account ID / IAM role name. Never persist STS request or response bodies.
	owner, role, ok := strings.Cut(a.Role, "/")
	if !ok || owner == "" || role == "" {
		return c, errors.New("role requires accountId/roleName")
	}
	req, e := signed(ctx, "https://sts.bj.baidubce.com", "/v1/credential", map[string]string{"assumeRole": "", "accountId": owner, "roleName": role, "durationSeconds": "3600"}, nil, c)
	if e != nil {
		return c, e
	}
	id, e := b.store.StartRequest(a, "bj", "AssumeRole", "/v1/credential", 0, nil, 1024)
	if e != nil {
		return c, e
	}
	started := time.Now()
	res, err := b.http.Do(req)
	status := 0
	out := identity{}
	if err == nil {
		status = res.StatusCode
		data, re := transport.ReadBounded(res.Body, 1<<20)
		res.Body.Close()
		if re != nil || status/100 != 2 || json.Unmarshal(data, &out) != nil || out.AccessKeyID == "" || out.Secret == "" || out.Token == "" || !out.Expiration.After(time.Now()) {
			err = errors.New("invalid STS response")
		}
	}
	state := "ok"
	if err != nil {
		state = "failed"
	}
	if e = b.store.FinishRequest(id, state, status, "", "", time.Since(started), nil, nil, 1024); e != nil {
		return identity{}, e
	}
	if err != nil {
		return identity{}, fmt.Errorf("STS credential refresh failed (HTTP %d)", status)
	}
	b.creds[a.ID] = out
	return out, nil
}
