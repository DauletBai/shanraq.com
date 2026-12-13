package storage

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// S3Config describes an existing private bucket and a regional HTTPS endpoint.
// Requests use path-style addressing unless VirtualHost is enabled.
type S3Config struct {
	Endpoint     string
	Bucket       string
	Region       string
	AccessKey    string
	SecretKey    string
	SessionToken string
	VirtualHost  bool
	Client       *http.Client
}

type s3Backend struct {
	base   string
	client http.Client
	config S3Config
}

var bucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
var regionName = regexp.MustCompile(`^[a-z0-9-]+$`)

// NewS3 signs single-object PUT, GET and DELETE requests with AWS Signature V4.
// The bucket must support conditional creation with If-None-Match.
func NewS3(c S3Config) (Backend, error) {
	u, err := url.Parse(c.Endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Path != "" && u.Path != "/" || u.RawPath != "" {
		return nil, errors.New("storage: expected an HTTPS S3 origin")
	}
	if !bucketName.MatchString(c.Bucket) || strings.Contains(c.Bucket, "..") || !regionName.MatchString(c.Region) || c.AccessKey == "" || c.SecretKey == "" || strings.ContainsAny(c.AccessKey+c.SessionToken, "\r\n\t ") {
		return nil, errors.New("storage: invalid S3 configuration")
	}
	if c.VirtualHost {
		u.Host = c.Bucket + "." + u.Host
		u.Path = ""
	} else {
		u.Path = "/" + c.Bucket
	}
	var client http.Client
	if c.Client != nil {
		client = *c.Client
	}
	if client.Timeout == 0 {
		client.Timeout = 30 * time.Second
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	client.Jar = nil
	return &s3Backend{base: u.String(), client: client, config: c}, nil
}

func mac(key []byte, data string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(data))
	return h.Sum(nil)
}

// sign covers the generated ASCII path and all application-set headers.
// Storage requests have no query parameters.
func (s *s3Backend) sign(req *http.Request, body []byte, now time.Time) {
	date := now.UTC().Format("20060102")
	stamp := now.UTC().Format("20060102T150405Z")
	payload := fmt.Sprintf("%x", sha256.Sum256(body))
	req.Header.Set("X-Amz-Date", stamp)
	req.Header.Set("X-Amz-Content-Sha256", payload)
	if s.config.SessionToken != "" {
		req.Header.Set("X-Amz-Security-Token", s.config.SessionToken)
	}
	names := []string{"host"}
	for name := range req.Header {
		names = append(names, strings.ToLower(name))
	}
	slices.Sort(names)
	var headers strings.Builder
	for _, name := range names {
		value := req.Header.Get(name)
		if name == "host" {
			value = req.URL.Host
		}
		fmt.Fprintf(&headers, "%s:%s\n", name, value)
	}
	signed := strings.Join(names, ";")
	canonical := strings.Join([]string{req.Method, req.URL.EscapedPath(), "", headers.String(), signed, payload}, "\n")
	scope := date + "/" + s.config.Region + "/s3/aws4_request"
	toSign := fmt.Sprintf("AWS4-HMAC-SHA256\n%s\n%s\n%x", stamp, scope, sha256.Sum256([]byte(canonical)))
	key := mac([]byte("AWS4"+s.config.SecretKey), date)
	for _, part := range []string{s.config.Region, "s3", "aws4_request"} {
		key = mac(key, part)
	}
	req.Header.Set("Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s,SignedHeaders=%s,Signature=%x", s.config.AccessKey, scope, signed, mac(key, toSign)))
}

func (s *s3Backend) request(ctx context.Context, method, key, typ string, data []byte, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, s.base+"/"+key, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if method == http.MethodPut {
		req.Header.Set("Content-Type", typ)
		req.Header.Set("If-None-Match", "*")
	}
	s.sign(req, data, time.Now())
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 && method != http.MethodPut {
		if method == http.MethodDelete {
			return nil, nil
		}
		return nil, ErrNotFound
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("storage: S3 %s returned HTTP %d", method, resp.StatusCode)
	}
	if method == http.MethodGet {
		return readBounded(resp.Body, limit)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return nil, nil
}

func (s *s3Backend) put(ctx context.Context, key, typ string, data []byte) error {
	_, err := s.request(ctx, http.MethodPut, key, typ, data, 0)
	return err
}

func (s *s3Backend) get(ctx context.Context, key string, limit int64) ([]byte, error) {
	return s.request(ctx, http.MethodGet, key, "", nil, limit)
}

func (s *s3Backend) remove(ctx context.Context, key string) error {
	_, err := s.request(ctx, http.MethodDelete, key, "", nil, 0)
	return err
}
