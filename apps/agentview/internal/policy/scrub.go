package policy

import (
	"net/netip"
	"regexp"
	"strings"
)

// Best-effort scrubbing of free text: log lines, condition and event
// messages. It is *not* a guarantee: a credential without a
// recognizable shape gets through. That's why logs are granted per
// namespace and the safe views never return free text they don't need.

const redacted = "[REDACTED]"

var (
	// user:password@ in URLs (git, database DSNs).
	urlCreds = regexp.MustCompile(`(://[^/\s:@]+):[^/\s@]+@`)
	// JSON Web Tokens: three base64url parts, the first starting with {" (eyJ).
	jwt = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}`)
	// Authorization: Bearer <token>.
	bearer = regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/=-]{8,}`)
	// password=…, "token": "…", api_key: …, access_token=… (the name may be
	// a suffix: access_token, db_password).
	keyValue = regexp.MustCompile(`(?i)(password|passwd|pwd|token|secret|api[_-]?key|access[_-]?key)("?\s*[:=]\s*"?)([^\s"'&,;}]+)`)
	// Candidates only; netip decides what's an address and whether it's public.
	ipv4 = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	ipv6 = regexp.MustCompile(`[0-9A-Fa-f]{0,4}(?::[0-9A-Fa-f]{0,4}){2,7}`)
)

// cgnat is 100.64.0.0/10, shared address space: not routable on the internet.
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// public reports whether a is a public address: CLAUDE.md treats public
// IPs as secrets. Private (RFC 1918, fc00::/7), loopback, link-local,
// CGNAT and unspecified addresses are kept: they're the cluster's own.
func public(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsGlobalUnicast() && !a.IsPrivate() && !cgnat.Contains(a)
}

// Scrub redacts credentials and public IP addresses in one line of text.
func Scrub(s string) string {
	s = urlCreds.ReplaceAllString(s, "$1:"+redacted+"@")
	s = jwt.ReplaceAllString(s, redacted)
	s = bearer.ReplaceAllString(s, "${1}"+redacted)
	s = keyValue.ReplaceAllString(s, "${1}${2}"+redacted)
	s = ipv4.ReplaceAllStringFunc(s, func(m string) string {
		if a, err := netip.ParseAddr(m); err == nil && public(a) {
			return redacted
		}
		return m
	})
	s = ipv6.ReplaceAllStringFunc(s, func(m string) string {
		if a, err := netip.ParseAddr(m); err == nil && a.Is6() && public(a) {
			return redacted
		}
		return m
	})
	return s
}

// ScrubMessage scrubs a condition or event message and cuts it to
// maxMessage bytes (on a rune boundary).
func ScrubMessage(s string) string {
	return cut(Scrub(s), maxMessage)
}

// maxLineBytes caps one log line: a single line can be megabytes.
const maxLineBytes = 2048

// ScrubLogs scrubs pod log lines and caps them: the last maxLines lines,
// each at most maxLineBytes, at most maxBytes in all (the newest lines win).
// PEM blocks are redacted from the BEGIN line to the END line.
func ScrubLogs(lines []string, maxLines, maxBytes int) []string {
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	out := make([]string, 0, len(lines))
	inPEM := false
	for _, l := range lines {
		switch {
		case strings.Contains(l, "-----BEGIN "):
			inPEM = !strings.Contains(l, "-----END ")
			l = redacted + " (PEM block)"
		case inPEM:
			if strings.Contains(l, "-----END ") {
				inPEM = false
			}
			continue
		default:
			l = cut(Scrub(l), maxLineBytes)
		}
		out = append(out, l)
	}
	// Keep the newest lines that fit in maxBytes.
	total, start := 0, len(out)
	for start > 0 && total+len(out[start-1])+1 <= maxBytes {
		start--
		total += len(out[start]) + 1
	}
	return out[start:]
}

// cut shortens s to at most n bytes without splitting a UTF-8 rune, and
// marks that it did.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	const mark = "…[cut]"
	n -= len(mark)
	for n > 0 && !utf8Start(s[n]) {
		n--
	}
	return s[:n] + mark
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }
