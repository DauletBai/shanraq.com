// Package jethttp implements an experimental, deliberately narrow HTTP/1.1
// profile. Parsing and matching have no dependencies. No fallback parser
// may reinterpret bytes rejected here.
package jethttp

const MaxHeader = 2048

// Request borrows its slices until the connection reads again.
type Request struct {
	Path, Host []byte
	Head       bool
}

// End locates one complete header. Resume at the previous buffer length
// after a short read. Zero means incomplete, -1 means over budget.
func End(buf []byte, previous int) int {
	for i := max(previous, 3); i < min(len(buf), MaxHeader); i++ {
		if buf[i] == '\n' && string(buf[i-3:i]) == "\r\n\r" {
			return i + 1
		}
	}
	if len(buf) >= MaxHeader {
		return -1
	}
	return 0
}

func alpha(c byte) bool { c |= 32; return c >= 'a' && c <= 'z' }
func digit(c byte) bool { return c >= '0' && c <= '9' }

func validPath[T string | []byte](path T) bool {
	if len(path) == 0 || path[0] != '/' {
		return false
	}
	if len(path) == 1 {
		return true
	}
	start := 1
	for i := 1; i <= len(path); i++ {
		if i == len(path) || path[i] == '/' {
			if start == i || string(path[start:i]) == "." || string(path[start:i]) == ".." {
				return false
			}
			start = i + 1
			continue
		}
		c := path[i]
		if !alpha(c) && !digit(c) && c != '-' && c != '_' && c != '.' && c != '~' {
			return false
		}
	}
	return true
}

// ValidHost accepts DNS-style host names without a port.
func ValidHost[T string | []byte](host T) bool {
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	start := 0
	for i := 0; i <= len(host); i++ {
		if i == len(host) || host[i] == '.' {
			if i == start || i-start > 63 || host[start] == '-' || host[i-1] == '-' {
				return false
			}
			start = i + 1
		} else if c := host[i]; !alpha(c) && !digit(c) && c != '-' {
			return false
		}
	}
	return true
}

func (r Request) Allows(host string) bool {
	if len(host) != len(r.Host) || len(host) == 0 {
		return false
	}
	for i, c := range r.Host {
		if c != host[i] && (!alpha(c) || c|32 != host[i]|32) {
			return false
		}
	}
	return true
}

// Parse consumes exactly one complete block. A closed allowlist excludes
// bodies, framing, credentials, upgrades and connection-specific headers.
func Parse(buf []byte) (Request, bool) {
	if len(buf) > MaxHeader || len(buf) < 4 {
		return Request{}, false
	}
	var r Request
	switch {
	case string(buf[:4]) == "GET ":
		buf = buf[4:]
	case len(buf) >= 5 && string(buf[:5]) == "HEAD ":
		r.Head = true
		buf = buf[5:]
	default:
		return Request{}, false
	}
	return parseTarget(buf, r, nil)
}

func parseTarget(buf []byte, r Request, size *int) (Request, bool) {
	i := 0
	for i < len(buf) && buf[i] != ' ' {
		i++
	}
	const version = " HTTP/1.1\r\n"
	if i+len(version) > len(buf) || string(buf[i:i+len(version)]) != version {
		return Request{}, false
	}
	target := buf[:i]
	pathEnd := 0
	for pathEnd < len(target) && target[pathEnd] != '?' {
		pathEnd++
	}
	r.Path = target[:pathEnd:pathEnd]
	if !validPath(r.Path) {
		return Request{}, false
	}
	for _, c := range target[pathEnd:] {
		if c < 33 || c > 126 || c == '#' || c == '\\' {
			return Request{}, false
		}
	}
	buf = buf[i+len(version):]
	const lengthField, typeField = 32, 64
	var seen uint8
	for len(buf) > 2 {
		colon := 0
		for colon < len(buf) && buf[colon] != ':' {
			colon++
		}
		if colon+2 > len(buf) || buf[colon+1] != ' ' {
			return Request{}, false
		}
		var field uint8
		switch string(buf[:colon]) {
		case "Host":
			field = 1
		case "User-Agent":
			field = 2
		case "Accept":
			field = 4
		case "Accept-Language":
			field = 8
		case "Accept-Encoding":
			field = 16
		case "Content-Length":
			field = lengthField
		case "Content-Type":
			field = typeField
		default:
			return Request{}, false
		}
		if seen&field != 0 || (field >= lengthField && size == nil) {
			return Request{}, false
		}
		seen |= field
		buf = buf[colon+2:]
		end := 0
		for end < len(buf) && buf[end] != '\r' {
			if buf[end] < 32 || buf[end] > 126 {
				return Request{}, false
			}
			end++
		}
		if end == 0 || end+2 > len(buf) || buf[end+1] != '\n' || buf[0] == ' ' || buf[end-1] == ' ' {
			return Request{}, false
		}
		switch field {
		case lengthField:
			if end > 5 || buf[0] == '0' {
				return Request{}, false
			}
			n := 0
			for _, c := range buf[:end] {
				if !digit(c) {
					return Request{}, false
				}
				n = n*10 + int(c-'0')
			}
			if n > MaxBody {
				return Request{}, false
			}
			*size = n
		case typeField:
			if string(buf[:end]) != "application/json" {
				return Request{}, false
			}
		case 1:
			r.Host = buf[:end:end]
			if !ValidHost(r.Host) {
				return Request{}, false
			}
		}
		buf = buf[end+2:]
	}
	if seen&1 == 0 || (size != nil && seen&(lengthField|typeField) != lengthField|typeField) || string(buf) != "\r\n" {
		return Request{}, false
	}
	return r, true
}

// MaxBody bounds a single JSON mutation on the opt-in API listener.
const MaxBody = 64 << 10

// ParseAPI parses just the header. Callers must consume exactly size bytes
// before parsing another message. The read-only Parse profile stays separate.
func ParseAPI(buf []byte) (req Request, method string, size int, ok bool) {
	if len(buf) > MaxHeader || len(buf) < 4 {
		return
	}
	switch {
	case string(buf[:4]) == "GET ":
		method = "GET"
	case len(buf) >= 5 && string(buf[:5]) == "HEAD ":
		method, req.Head = "HEAD", true
	case len(buf) >= 7 && string(buf[:7]) == "DELETE ":
		method = "DELETE"
	case len(buf) >= 5 && string(buf[:5]) == "POST ":
		method = "POST"
	case string(buf[:4]) == "PUT ":
		method = "PUT"
	case len(buf) >= 6 && string(buf[:6]) == "PATCH ":
		method = "PATCH"
	default:
		return
	}
	var length *int
	switch method {
	case "POST", "PUT", "PATCH":
		length = &size
	}
	req, ok = parseTarget(buf[len(method)+1:], req, length)
	return
}
