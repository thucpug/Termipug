package gdrive

import (
	"bytes"
	"context"
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"time"
)

const (
	maxFileSize  = 32 << 20 // vault and share files
	maxReplySize = 1 << 20  // JSON answers

	maxTries    = 5 // for 429, 5xx and rate limits
	maxNetTries = 2 // a kept-alive connection may have died while the PC slept

	baseDelay = 500 * time.Millisecond
	maxDelay  = 30 * time.Second
)

type request struct {
	method, url string
	contentType string
	body        []byte
	limit       int64 // largest accepted response, default maxReplySize
}

type response struct {
	status int
	body   []byte
}

// send performs r, retrying what is worth retrying, and returns the last
// answer whatever its status. bearer may be empty.
//
// Raw transport errors are replaced by ErrOffline: they carry nothing the user
// can act on, and leaving them out makes sure no secret slips into a message.
func (c *Client) send(ctx context.Context, r request, bearer string) (*response, error) {
	netTries := 0
	for try := 1; ; try++ {
		res, retryAfter, err := c.once(ctx, r, bearer)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		switch {
		case err == ErrTooLarge:
			return nil, err
		case err != nil:
			if netTries++; netTries >= maxNetTries {
				return nil, ErrOffline
			}
		case !retryable(res):
			return res, nil
		case try >= maxTries:
			return nil, errBusy
		}
		if err := c.sleep(ctx, backoff(try, retryAfter)); err != nil {
			return nil, err
		}
	}
}

func (c *Client) once(ctx context.Context, r request, bearer string) (*response, time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, r.method, r.url, bytes.NewReader(r.body))
	if err != nil {
		return nil, 0, err
	}
	if r.contentType != "" {
		req.Header.Set("Content-Type", r.contentType)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	limit := r.limit
	if limit == 0 || res.StatusCode >= 300 {
		limit = maxReplySize
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, 0, err
	}
	if int64(len(body)) > limit {
		return nil, 0, ErrTooLarge
	}
	var after time.Duration
	if n, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && n > 0 {
		after = time.Duration(min(n, 3600)) * time.Second
	}
	return &response{res.StatusCode, body}, after, nil
}

func retryable(r *response) bool {
	return r.status == http.StatusTooManyRequests || r.status >= 500 ||
		r.status == http.StatusForbidden && isRateLimit(apiReason(r.body))
}

// backoff doubles from baseDelay and adds up to 100% jitter, so machines that
// were throttled together do not come back together.
func backoff(try int, retryAfter time.Duration) time.Duration {
	d := baseDelay << (try - 1)
	d += rand.N(d)
	return min(max(d, retryAfter), maxDelay)
}

// call performs an authorized Drive request and turns every status other than
// 2xx and those in accept into an error.
func (c *Client) call(ctx context.Context, r request, accept ...int) (*response, error) {
	rejected := ""
	for {
		token, err := c.accessToken(ctx, rejected)
		if err != nil {
			return nil, err
		}
		res, err := c.send(ctx, r, token)
		if err != nil {
			return nil, err
		}
		if res.status >= 200 && res.status < 300 {
			return res, nil
		}
		for _, s := range accept {
			if res.status == s {
				return res, nil
			}
		}
		if res.status == http.StatusUnauthorized && rejected == "" {
			rejected = token // expired early or clock is wrong: refresh once
			continue
		}
		return nil, driveError(res.status, res.body)
	}
}
