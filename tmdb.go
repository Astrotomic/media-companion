package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

type API struct {
	client  *http.Client
	token   string
	tick    <-chan time.Time
	base    string
	metrics *metrics
}

func (a API) get(ctx context.Context, path string, q url.Values, out any) error {
	for attempt := 0; attempt < 7; attempt++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-a.tick:
		}
		req, e := http.NewRequestWithContext(ctx, "GET", a.base+path+"?"+q.Encode(), nil)
		if e != nil {
			return e
		}
		req.Header.Set("Authorization", "Bearer "+a.token)
		a.metrics.request()
		started := time.Now()
		r, e := a.client.Do(req)
		code := 0
		if r != nil {
			code = r.StatusCode
		}
		a.metrics.response(time.Since(started), code)
		delay := time.Duration(1<<attempt) * time.Second
		if e == nil {
			if r.StatusCode == 200 {
				e = json.NewDecoder(r.Body).Decode(out)
				r.Body.Close()
				return e
			}
			io.Copy(io.Discard, r.Body)
			r.Body.Close()
			if r.StatusCode != 429 && r.StatusCode < 500 {
				return fmt.Errorf("%s: HTTP %d", path, r.StatusCode)
			}
			if n, err := strconv.Atoi(r.Header.Get("Retry-After")); err == nil && n > 0 {
				delay = time.Duration(n) * time.Second
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
			a.metrics.retry()
		}
	}
	return fmt.Errorf("retry exhausted: %s", path)
}
