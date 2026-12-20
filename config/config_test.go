package config

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func from(env map[string]string) (HTTP, error) {
	return loadHTTP(func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	})
}

func TestHTTP(t *testing.T) {
	c, err := from(nil)
	if err != nil || c.Production || c.Addr != "127.0.0.1:8080" || c.AccessLog || c.NativeHTTP || c.StandardHTTP ||
		c.DrainDelay != 0 || c.ShutdownTimeout != 10*time.Second || len(c.AllowedHosts) != 0 {
		t.Fatal(c, err)
	}
	c, err = from(map[string]string{
		"APP_ENV": "production", "HTTP_ALLOWED_HOSTS": "example.com, [::1]:8443, localhost, [::1]",
		"HTTP_ADDR": "[::1]:9000", "HTTP_ACCESS_LOG": "1", "HTTP_NATIVE": "true",
		"HTTP_DRAIN_DELAY": "500ms", "HTTP_SHUTDOWN_TIMEOUT": "1m",
	})
	if err != nil || !c.Production || !c.AccessLog || !c.NativeHTTP || c.DrainDelay != time.Second/2 ||
		c.ShutdownTimeout != time.Minute || len(c.AllowedHosts) != 4 || c.AllowedHosts[1] != "[::1]:8443" {
		t.Fatal(c, err)
	}
	disabled, err := from(map[string]string{"HTTP_NATIVE": "0"})
	if err != nil || !disabled.StandardHTTP || disabled.NativeHTTP {
		t.Fatal(disabled, err)
	}
	if _, err = from(map[string]string{"APP_ENV": "production"}); err == nil {
		t.Fatal("missing production host list")
	}
	for name, inputs := range map[string][]string{
		"APP_ENV":               {"prod", "", "secret-value"},
		"HTTP_ADDR":             {"bad", "host:65536", "https://site:80", "a b:443", "[host]:80"},
		"HTTP_ALLOWED_HOSTS":    {"", "example.com,", "user@host", "*.test", "site.test/path", ":80", "site:0", "[bad]", "a..b", "::1"},
		"HTTP_DRAIN_DELAY":      {"-1s", "3"},
		"HTTP_SHUTDOWN_TIMEOUT": {"0", "-1s", "99years"},
		"HTTP_ACCESS_LOG":       {"sometimes"},
		"HTTP_NATIVE":           {"auto", ""},
	} {
		for _, input := range inputs {
			if _, err := from(map[string]string{name: input}); err == nil || !strings.Contains(err.Error(), name) || strings.Contains(err.Error(), "secret-value") {
				t.Errorf("invalid %s %q: %v", name, input, err)
			}
		}
	}
}

func TestNativeLoopback(t *testing.T) {
	for _, addr := range []string{"localhost:8080", ":8080", "0.0.0.0:0", "192.0.2.1:0", "[::]:0"} {
		if _, err := from(map[string]string{"HTTP_NATIVE": "1", "HTTP_ADDR": addr}); err == nil || !strings.Contains(err.Error(), "HTTP_NATIVE") {
			t.Errorf("address %q: %v", addr, err)
		}
	}
}

func TestSecret(t *testing.T) {
	const name = "SHANRAQ_TEST_CREDENTIAL"
	const value = "  private-value  "
	path := filepath.Join(t.TempDir(), "private-path")
	if _, err := LoadSecret(name); err == nil {
		t.Fatal("missing secret accepted")
	}
	t.Setenv(name+"_FILE", path)
	for _, data := range []string{"", "\n", "a\x00b", strings.Repeat("x", 65537), value + "\r\n"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		s, err := LoadSecret(name)
		if data != value+"\r\n" {
			if err == nil || strings.Contains(err.Error(), path) {
				t.Fatal("invalid secret file", err)
			}
		} else if err != nil || s.Reveal() != value {
			t.Fatal("wrong file content", err)
		}
	}
	t.Setenv(name, value)
	if _, err := LoadSecret(name); err == nil || strings.Contains(err.Error(), value) || strings.Contains(err.Error(), path) {
		t.Fatal("ambiguous secret sources", err)
	}
}

func TestRedaction(t *testing.T) {
	const name = "SHANRAQ_TEST_TOKEN"
	const value = "private-value"
	t.Setenv(name, value)
	s, err := LoadSecret(name)
	if err != nil || s.Reveal() != value {
		t.Fatal("missing direct value", err)
	}
	var out bytes.Buffer
	slog.New(slog.NewJSONHandler(&out, nil)).Info("event", "token", s)
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{out.String(), string(b), fmt.Sprintf("%v %#v %q %s", s, s, s, s)} {
		if !strings.Contains(text, redacted) || strings.Contains(text, value) {
			t.Error("missing secret redaction")
		}
	}
}

func TestPublicNativeHTTP(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:8080", "[::]:80", "10.0.0.2:8000", "127.0.0.1:0"} {
		cfg, err := from(map[string]string{"HTTP_PUBLIC_NATIVE": "1", "HTTP_ADDR": addr, "HTTP_ALLOWED_HOSTS": "example.test,example.test:8080"})
		if err != nil || !cfg.PublicNativeHTTP || cfg.NativeHTTP || cfg.StandardHTTP {
			t.Fatalf("%q: %+v %v", addr, cfg, err)
		}
	}
	for _, env := range []map[string]string{
		{"HTTP_PUBLIC_NATIVE": "maybe"},
		{"HTTP_PUBLIC_NATIVE": "true"},
		{"HTTP_PUBLIC_NATIVE": "true", "HTTP_ALLOWED_HOSTS": "*"},
		{"HTTP_PUBLIC_NATIVE": "true", "HTTP_ALLOWED_HOSTS": "example.test", "HTTP_ADDR": ":8080"},
		{"HTTP_PUBLIC_NATIVE": "1", "HTTP_ALLOWED_HOSTS": "example.test", "HTTP_ADDR": "localhost:8080"},
		{"HTTP_PUBLIC_NATIVE": "1", "HTTP_ALLOWED_HOSTS": "example.test", "HTTP_NATIVE": "0"},
		{"HTTP_PUBLIC_NATIVE": "1", "HTTP_ALLOWED_HOSTS": "example.test", "HTTP_NATIVE": "1"},
	} {
		if _, err := from(env); err == nil {
			t.Errorf("accepted %v", env)
		}
	}
}
