// Package config loads application settings explicitly at startup.
package config

import (
	"errors"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"
)

// HTTP holds a validated snapshot of the server environment.
type HTTP struct {
	Production   bool
	Addr         string
	AllowedHosts []string
	AccessLog    bool
	// Leave transport switches unset for automatic per-route selection.
	// StandardHTTP disables even explicitly marked bounded reads.
	StandardHTTP bool
	// NativeHTTP opts every GetJSON route into bounded loopback reads.
	NativeHTTP bool
	// PublicNativeHTTP enables marked HTTP/1.1 reads on an explicit IP,
	// including a non-loopback interface. It requires a host allowlist.
	PublicNativeHTTP bool
	DrainDelay       time.Duration
	ShutdownTimeout  time.Duration
}

// LoadHTTP reads the process environment once. Errors name the setting
// without echoing its value.
func LoadHTTP() (HTTP, error) {
	return loadHTTP(os.LookupEnv)
}

func loadHTTP(lookup func(string) (string, bool)) (HTTP, error) {
	get := func(name, fallback string) string {
		if value, ok := lookup(name); ok {
			return value
		}
		return fallback
	}
	var cfg HTTP
	switch get("APP_ENV", "development") {
	case "development":
	case "production":
		cfg.Production = true
	default:
		return HTTP{}, errors.New("APP_ENV: expected development or production")
	}
	cfg.Addr = get("HTTP_ADDR", "127.0.0.1:8080")
	host, port, err := net.SplitHostPort(cfg.Addr)
	if err != nil || (port != "0" && !validPort(port)) || (host != "" && !validHost(host)) || cfg.Addr != net.JoinHostPort(host, port) {
		return HTTP{}, errors.New("HTTP_ADDR: expected host and numeric port")
	}
	if list, ok := lookup("HTTP_ALLOWED_HOSTS"); ok {
		for entry := range strings.SplitSeq(list, ",") {
			entry = strings.TrimSpace(entry)
			if !ValidAuthority(entry) {
				return HTTP{}, errors.New("HTTP_ALLOWED_HOSTS: expected literal hosts with optional ports")
			}
			cfg.AllowedHosts = append(cfg.AllowedHosts, entry)
		}
	}
	if cfg.Production && len(cfg.AllowedHosts) == 0 {
		return HTTP{}, errors.New("HTTP_ALLOWED_HOSTS: required in production")
	}
	cfg.AccessLog, err = strconv.ParseBool(get("HTTP_ACCESS_LOG", "0"))
	if err != nil {
		return HTTP{}, errors.New("HTTP_ACCESS_LOG: expected a boolean")
	}
	if setting, set := lookup("HTTP_NATIVE"); set {
		cfg.NativeHTTP, err = strconv.ParseBool(setting)
		if err != nil {
			return HTTP{}, errors.New("HTTP_NATIVE: expected a boolean")
		}
		cfg.StandardHTTP = !cfg.NativeHTTP
	}
	cfg.PublicNativeHTTP, err = strconv.ParseBool(get("HTTP_PUBLIC_NATIVE", "0"))
	if err != nil {
		return HTTP{}, errors.New("HTTP_PUBLIC_NATIVE: expected a boolean")
	}
	if cfg.PublicNativeHTTP {
		if err := cfg.ValidatePublicNativeHTTP(); err != nil {
			return HTTP{}, err
		}
	}
	if cfg.NativeHTTP {
		if err := cfg.ValidateNativeHTTP(); err != nil {
			return HTTP{}, err
		}
	}
	cfg.DrainDelay, err = time.ParseDuration(get("HTTP_DRAIN_DELAY", "0s"))
	if err != nil || cfg.DrainDelay < 0 {
		return HTTP{}, errors.New("HTTP_DRAIN_DELAY: expected a nonnegative duration")
	}
	cfg.ShutdownTimeout, err = time.ParseDuration(get("HTTP_SHUTDOWN_TIMEOUT", "10s"))
	if err != nil || cfg.ShutdownTimeout <= 0 {
		return HTTP{}, errors.New("HTTP_SHUTDOWN_TIMEOUT: expected a positive duration")
	}
	return cfg, nil
}

// ValidateNativeHTTP also checks configurations constructed directly in Go.
func (cfg HTTP) ValidateNativeHTTP() error {
	addr, err := netip.ParseAddrPort(cfg.Addr)
	if err != nil || !addr.Addr().IsLoopback() || addr.Addr().Zone() != "" {
		return errors.New("HTTP_NATIVE: HTTP_ADDR must be a numeric loopback address and port")
	}
	return nil
}

// ValidatePublicNativeHTTP checks the explicit listener and host policy
// even for applications that construct HTTP directly.
func (cfg HTTP) ValidatePublicNativeHTTP() error {
	if cfg.StandardHTTP || cfg.NativeHTTP {
		return errors.New("HTTP_PUBLIC_NATIVE: leave HTTP_NATIVE unset")
	}
	addr, err := netip.ParseAddrPort(cfg.Addr)
	if err != nil || addr.Addr().Zone() != "" {
		return errors.New("HTTP_PUBLIC_NATIVE: HTTP_ADDR must be a numeric IP and port")
	}
	if len(cfg.AllowedHosts) == 0 {
		return errors.New("HTTP_PUBLIC_NATIVE: HTTP_ALLOWED_HOSTS is required")
	}
	for _, host := range cfg.AllowedHosts {
		if !ValidAuthority(host) {
			return errors.New("HTTP_PUBLIC_NATIVE: invalid HTTP_ALLOWED_HOSTS")
		}
	}
	return nil
}

func validPort(port string) bool {
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n > 0
}

// ValidAuthority reports whether s is a literal host with an optional numeric
// port, using the same rules as HTTP_ALLOWED_HOSTS.
func ValidAuthority(s string) bool {
	if host, port, err := net.SplitHostPort(s); err == nil {
		return validPort(port) && validHost(host) && s == net.JoinHostPort(host, port)
	}
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		ip, err := netip.ParseAddr(s[1 : len(s)-1])
		return err == nil && ip.Is6() && ip.Zone() == ""
	}
	return !strings.Contains(s, ":") && validHost(s)
}

func validHost(s string) bool {
	if ip, err := netip.ParseAddr(s); err == nil {
		return ip.Zone() == ""
	}
	s = strings.TrimSuffix(s, ".")
	if len(s) > 253 {
		return false
	}
	for label := range strings.SplitSeq(s, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}
