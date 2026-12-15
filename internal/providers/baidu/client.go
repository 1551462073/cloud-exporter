package baidu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/1551462073/cloud-exporter/internal/codec"
	"github.com/1551462073/cloud-exporter/internal/config"
	"github.com/1551462073/cloud-exporter/internal/metric"
	"github.com/1551462073/cloud-exporter/internal/providers"
	"github.com/1551462073/cloud-exporter/internal/transport"
	bcelog "github.com/baidubce/bce-sdk-go/util/log"
)

func init() { bcelog.SetLogLevel(bcelog.ERROR) }

type apiError struct {
	Action    string
	Status    int
	Code      string
	RequestID string
}

func (e *apiError) RequestDetails() (string, int, string, string) {
	return e.Action, e.Status, e.Code, e.RequestID
}

func (e *apiError) Error() string {
	if e.Status == 0 {
		return e.Action + ": no HTTP response"
	}
	detail := fmt.Sprintf("%s: HTTP %d (%s)", e.Action, e.Status, e.Code)
	if e.RequestID != "" {
		detail += " requestId=" + e.RequestID
	}
	return detail
}

type BCM struct {
	cfg      *config.Config
	store    providers.Archive
	http     *http.Client
	endpoint func(string) string
	gate     sync.Mutex
	next     map[string]time.Time
	credMu   sync.Mutex
	creds    map[string]identity
	catalogs map[string]catalogCache
}

type catalogCache struct {
	until   time.Time
	targets []metric.Target
}

func New(c *config.Config, s providers.Archive, client *http.Client) *BCM {
	return &BCM{cfg: c, store: s, http: client, endpoint: func(region string) string {
		if region == "global" {
			region = "bj"
		}
		return "https://bcm." + region + ".baidubce.com"
	}, next: map[string]time.Time{}, creds: map[string]identity{}, catalogs: map[string]catalogCache{}}
}

func wait(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (b *BCM) throttle(ctx context.Context, key string) error {
	b.gate.Lock()
	n := time.Now()
	if b.next[key].After(n) {
		n = b.next[key]
	}
	b.next[key] = n.Add(time.Second / time.Duration(b.cfg.Collection.QPS))
	b.gate.Unlock()
	return wait(ctx, time.Until(n))
}

func (b *BCM) call(ctx context.Context, a config.Account, region, action string, payload any, pages *dataPages) (int64, []byte, error) {
	path := "/v3/bcm/query"
	if strings.HasSuffix(action, "Catalogs") {
		path = "/v3/bcm"
	}
	for retry := 0; retry < 3; retry++ {
		if e := b.throttle(ctx, a.ID); e != nil {
			return 0, nil, e
		}
		size, e := b.store.Size()
		if e != nil {
			return 0, nil, e
		}
		if size >= int64(b.cfg.Storage.MaxMiB)<<20 {
			return 0, nil, errors.New("storage high-water mark reached")
		}
		cred, e := b.credentials(ctx, a)
		if e != nil {
			return 0, nil, e
		}
		body := codec.JSON(payload)
		req, e := signed(ctx, b.endpoint(region), path, map[string]string{"action": action}, body, cred)
		if e != nil {
			return 0, nil, e
		}
		known := []string{cred.AccessKeyID, cred.Secret, cred.Token, req.Header.Get("Authorization")}
		id, e := b.store.StartRequest(a, region, action, path, retry, safeJSON(body, known), b.cfg.Storage.CompressBytes)
		if e != nil {
			return 0, nil, e
		}
		started := time.Now()
		res, err := b.http.Do(req)
		status := 0
		rid := ""
		var data []byte
		var envelope struct {
			Success   bool
			Code      string
			RequestID string
		}
		if err == nil {
			status = res.StatusCode
			rid = redact(res.Header.Get("x-bce-request-id"), known).(string)
			data, err = transport.ReadBounded(res.Body, 64<<20)
			res.Body.Close()
			if err == nil {
				data = safeJSON(data, known)
				err = json.Unmarshal(data, &envelope)
				if rid == "" {
					rid = envelope.RequestID
				}
			}
		}
		state := "failed"
		var meta *metric.DecodeMeta
		var pageErr error
		if pages != nil {
			meta = &pages.meta
		}
		if err == nil && status/100 == 2 && envelope.Success {
			state = "ok"
			if pages != nil {
				pageErr = pages.validate(data)
				if pageErr != nil {
					state = "invalid_page"
				}
			}
		}
		if e = b.store.FinishRequest(id, state, status, envelope.Code, rid, time.Since(started), data, meta, b.cfg.Storage.CompressBytes); e != nil {
			return 0, nil, e
		}
		if state == "ok" {
			return id, data, nil
		}
		if pageErr != nil {
			return id, nil, fmt.Errorf("%s request %d: %w", action, id, pageErr)
		}
		if ctx.Err() != nil {
			return 0, nil, ctx.Err()
		}
		if (status != 0 && status != 429 && status < 500) || retry == 2 {
			return id, nil, &apiError{Action: action, Status: status, Code: envelope.Code, RequestID: rid}
		}
		if e = wait(ctx, time.Second<<retry); e != nil {
			return id, nil, e
		}
	}
	panic("unreachable")
}

func authenticationCode(code string) bool {
	switch code {
	case "SignatureEmpty", "IamSignatureInvalid", "InvalidAccessKeyId", "SignatureDoesNotMatch", "RequestExpired", "AccessDenied":
		return true
	}
	return false
}

func (e *apiError) CoverageState() string {
	if e.Status == 401 || e.Status == 403 || authenticationCode(e.Code) {
		return "denied"
	}
	return "failed"
}
