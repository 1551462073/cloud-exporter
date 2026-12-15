package transport

import (
	"errors"
	"io"
	"net/http"
	"time"
)

func Client() *http.Client {
	return &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func ReadBounded(r io.Reader, n int64) ([]byte, error) {
	b, e := io.ReadAll(io.LimitReader(r, n+1))
	if e != nil || int64(len(b)) > n {
		return nil, errors.New("response unavailable or exceeds size limit")
	}
	return b, nil
}
