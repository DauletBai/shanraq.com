package jethttp

// Fields borrows the header buffer. Only the backend profile accepts
// credentials and connection options. Never forward raw fields to a handler.
type Fields struct {
	Query, Authorization, Accept, Language, Agent []byte
	Close, NoCache                                bool
	browser                                       bool
}

// ValidAuthority accepts a DNS-style name with an optional explicit port.
// The configuration and request must agree, including the port.
func ValidAuthority[T string | []byte](host T) bool {
	for i := len(host) - 1; i >= 0; i-- {
		if host[i] != ':' {
			continue
		}
		port := host[i+1:]
		if len(port) == 0 || len(port) > 5 || port[0] == '0' {
			return false
		}
		n := 0
		for j := 0; j < len(port); j++ {
			if !digit(port[j]) {
				return false
			}
			n = n*10 + int(port[j]-'0')
		}
		return n <= 65535 && ValidHost(host[:i])
	}
	return ValidHost(host)
}

func equalFold(value []byte, lower string) bool {
	if len(value) != len(lower) {
		return false
	}
	for i, c := range value {
		if c != lower[i] && (!alpha(c) || c|32 != lower[i]) {
			return false
		}
	}
	return true
}

const (
	hostField = 1 << iota
	agentField
	acceptField
	languageField
	encodingField
	lengthField
	typeField
	authField
	connectionField
	cacheField
)

func fieldName(name []byte, backend bool) uint32 {
	switch string(name) {
	case "Host":
		return hostField
	case "User-Agent":
		return agentField
	case "Accept":
		return acceptField
	case "Accept-Language":
		return languageField
	case "Accept-Encoding":
		return encodingField
	case "Content-Length":
		return lengthField
	case "Content-Type":
		return typeField
	}
	if backend {
		for i, key := range [...]string{"host", "user-agent", "accept", "accept-language", "accept-encoding", "content-length", "content-type", "authorization", "connection", "cache-control"} {
			if equalFold(name, key) {
				return 1 << i
			}
		}
	}
	return 0
}

// HeaderParser remembers one canonical Host line for a validated listener.
// Its zero value always takes the general path.
type HeaderParser struct{ hostLine string }

func NewHeaderParser(host string) (HeaderParser, bool) {
	if !ValidAuthority(host) {
		return HeaderParser{}, false
	}
	return HeaderParser{hostLine: "Host: " + host + "\r\n"}, true
}

func (p HeaderParser) Parse(buf []byte, fields *Fields, browser bool) (Request, string, int, bool) {
	*fields = Fields{browser: browser && len(buf) >= 4 && (string(buf[:4]) == "GET " || string(buf[:4]) == "HEAD")}
	return parseAPI(buf, fields, p.hostLine)
}

// ParseBackend reads one bounded JSON request header. It shares the framing
// rules of ParseAPI and rejects repeated fields regardless of casing.
func ParseBackend(buf []byte, fields *Fields) (Request, string, int, bool) {
	return HeaderParser{}.Parse(buf, fields, false)
}

// ParseWeb permits navigation metadata only on read requests.
func ParseWeb(buf []byte, fields *Fields) (Request, string, int, bool) {
	return HeaderParser{}.Parse(buf, fields, true)
}

func navigationField(name []byte) uint32 {
	for i, key := range [...]string{"sec-ch-ua", "sec-ch-ua-mobile", "sec-ch-ua-platform", "sec-fetch-dest", "sec-fetch-mode", "sec-fetch-site", "sec-fetch-user", "upgrade-insecure-requests", "pragma", "priority", "referer"} {
		if equalFold(name, key) {
			return (cacheField << 1) << i
		}
	}
	return 0
}
