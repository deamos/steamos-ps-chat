package psn

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	DefaultMaxRetries  = 3
	DefaultBaseBackoff = 250 * time.Millisecond
	DefaultUserAgent   = "okhttp/4.12.0"
	DefaultPSNAppVer   = "PlayStationApp-Android/26.10.0"
)

var partySessionIDRe = regexp.MustCompile(`/partySessions/([a-fA-F0-9-]{36})(?:/|$)`)

type HTTPClient struct {
	Base        *http.Client
	MaxRetries  int
	BaseBackoff time.Duration
	UserAgent   string
}

func NewHTTPClient(base *http.Client) *HTTPClient {
	if base == nil {
		base = &http.Client{Timeout: 15 * time.Second}
	}
	return &HTTPClient{
		Base:        base,
		MaxRetries:  DefaultMaxRetries,
		BaseBackoff: DefaultBaseBackoff,
		UserAgent:   DefaultUserAgent,
	}
}

func (c *HTTPClient) Do(ctx context.Context, req *http.Request) (*http.Response, error) {
	var bodyBytes []byte
	if req.Body != nil {
		var err error
		bodyBytes, err = io.ReadAll(req.Body)
		_ = req.Body.Close()
		if err != nil {
			return nil, err
		}
	}

	maxRetries := c.MaxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}
	baseBackoff := c.BaseBackoff
	if baseBackoff <= 0 {
		baseBackoff = DefaultBaseBackoff
	}

	var lastResp *http.Response
	for attempt := 0; attempt <= maxRetries; attempt++ {
		cloned := req.Clone(ctx)
		if cloned.Header.Get("User-Agent") == "" && c.UserAgent != "" {
			cloned.Header.Set("User-Agent", c.UserAgent)
		}
		if cloned.Header.Get("Accept-Language") == "" {
			cloned.Header.Set("Accept-Language", "en-US")
		}
		if cloned.Header.Get("X-PSN-APP-VER") == "" {
			cloned.Header.Set("X-PSN-APP-VER", DefaultPSNAppVer)
		}
		if cloned.Header.Get("X-PSN-REQUEST-ID") == "" {
			cloned.Header.Set("X-PSN-REQUEST-ID", uuid.NewString())
		}
		if strings.Contains(cloned.URL.Path, "/sessionManager/") && cloned.Header.Get("X-PSN-SESSION-MANAGER-SESSION-IDS") == "" {
			if m := partySessionIDRe.FindStringSubmatch(cloned.URL.Path); len(m) == 2 {
				cloned.Header.Set("X-PSN-SESSION-MANAGER-SESSION-IDS", m[1])
			}
		}
		if bodyBytes != nil {
			cloned.Body = io.NopCloser(bytes.NewReader(bodyBytes))
			cloned.ContentLength = int64(len(bodyBytes))
		}

		resp, err := c.Base.Do(cloned)
		if err != nil {
			if attempt == maxRetries || ctx.Err() != nil {
				return nil, err
			}
			if waitErr := sleepContext(ctx, backoffDuration(baseBackoff, attempt)); waitErr != nil {
				return nil, waitErr
			}
			continue
		}

		if !shouldRetryStatus(resp.StatusCode) || attempt == maxRetries {
			return resp, nil
		}

		status := resp.StatusCode
		delay := retryDelay(resp, baseBackoff, attempt)
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		lastResp = resp
		if deadline, ok := ctx.Deadline(); ok && time.Now().Add(delay).After(deadline) {
			return nil, fmt.Errorf("psn http %s %s: status %d (retry after %s)", cloned.Method, cloned.URL.Path, status, delay)
		}
		log.Printf("[psn-http] %s %s returned %d; retrying in %s (attempt %d/%d)", cloned.Method, cloned.URL.Path, status, delay, attempt+1, maxRetries)

		if waitErr := sleepContext(ctx, delay); waitErr != nil {
			return nil, fmt.Errorf("psn http %s %s: last status %d: %w", cloned.Method, cloned.URL.Path, status, waitErr)
		}
	}
	return lastResp, nil
}

func shouldRetryStatus(code int) bool {
	return code == http.StatusTooManyRequests || (code >= 500 && code <= 599)
}

func retryDelay(resp *http.Response, base time.Duration, attempt int) time.Duration {
	if ra := resp.Header.Get("Retry-After"); ra != "" {
		if secs, err := strconv.Atoi(ra); err == nil && secs >= 0 {
			d := time.Duration(secs) * time.Second
			if d > 30*time.Second {
				return 30 * time.Second
			}
			return d
		}
	}
	return backoffDuration(base, attempt)
}

func backoffDuration(base time.Duration, attempt int) time.Duration {
	d := base << attempt
	if d > 10*time.Second {
		return 10 * time.Second
	}
	return d
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
