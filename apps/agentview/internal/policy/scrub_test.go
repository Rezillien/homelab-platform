package policy

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestScrub(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		// credentials
		{"Authorization: Bearer abcdefghijklmnopqrstuvwxyz", "Authorization: Bearer [REDACTED]"},
		{"token eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0In0.c2lnbmF0dXJlLXZhbHVl here", "token [REDACTED] here"}, // gitleaks:allow: a made-up JWT ({"alg":"HS256"}.{"sub":"1234"}.signature-value), the scrubber's test input
		{"password=hunter2 user=bob", "password=[REDACTED] user=bob"},
		{`{"token": "abc123", "n": 1}`, `{"token": "[REDACTED]", "n": 1}`},
		{"access_token=abc&x=1", "access_token=[REDACTED]&x=1"},
		{"DB_PASSWORD: s3cr3t", "DB_PASSWORD: [REDACTED]"},
		{"api-key=k1 apikey:k2 API_KEY = k3", "api-key=[REDACTED] apikey:[REDACTED] API_KEY = [REDACTED]"},
		{"git clone https://bot:glpat-xyz@gitlab.com/r.git", "git clone https://bot:[REDACTED]@gitlab.com/r.git"},
		{"postgres://app:pw@postgres:5432/db", "postgres://app:[REDACTED]@postgres:5432/db"},
		// public addresses go, the cluster's own stay
		{"from 93.184.216.34:443", "from [REDACTED]:443"},
		{"dns 8.8.8.8", "dns [REDACTED]"},
		{"pod 10.42.0.7 lan 10.20.10.254 svc 172.16.0.1 lo 127.0.0.1 cgnat 100.64.1.1", "pod 10.42.0.7 lan 10.20.10.254 svc 172.16.0.1 lo 127.0.0.1 cgnat 100.64.1.1"},
		{"v6 2001:4860:4860::8888 ula fd00::1 ll fe80::1 lo ::1", "v6 [REDACTED] ula fd00::1 ll fe80::1 lo ::1"},
		// look-alikes that must survive
		{"12:30:45 00:00:5E:00:53:00 v1.2.3 tokenizer=bpe secret_name=db", "12:30:45 00:00:5E:00:53:00 v1.2.3 tokenizer=bpe secret_name=db"},
		{"999.1.1.1", "999.1.1.1"},
	} {
		if got := Scrub(tt.in); got != tt.want {
			t.Errorf("Scrub(%q)\n got %q\nwant %q", tt.in, got, tt.want)
		}
	}
}

func TestScrubMessageCuts(t *testing.T) {
	m := ScrubMessage(strings.Repeat("é", 400)) // 2 bytes each: the cut must not split one
	if len(m) > maxMessage || !utf8.ValidString(m) || !strings.HasSuffix(m, "…[cut]") {
		t.Errorf("%d bytes, valid %v: %q", len(m), utf8.ValidString(m), m[len(m)-20:])
	}
	if ScrubMessage("short") != "short" {
		t.Error("short message changed")
	}
}

func TestScrubLogs(t *testing.T) {
	lines := []string{
		"old line",
		"start",
		"-----BEGIN RSA PRIVATE KEY-----",
		"MIIEowIBAAKCAQEA",
		"-----END RSA PRIVATE KEY-----",
		"inline -----BEGIN CERTIFICATE----- abc -----END CERTIFICATE-----",
		"password=hunter2",
		strings.Repeat("x", 5000),
		"last",
	}
	out := ScrubLogs(lines, 8, 1<<20)
	all := strings.Join(out, "\n")
	if strings.Contains(all, "old line") {
		t.Error("more than maxLines kept")
	}
	if strings.Contains(all, "MIIE") || strings.Contains(all, "abc") || strings.Contains(all, "hunter2") {
		t.Errorf("secret kept:\n%s", all)
	}
	if strings.Count(all, "[REDACTED] (PEM block)") != 2 {
		t.Errorf("PEM blocks not each replaced by one marker:\n%s", all)
	}
	for _, l := range out {
		if len(l) > maxLineBytes {
			t.Errorf("a %d-byte line", len(l))
		}
	}
	if out[len(out)-1] != "last" {
		t.Error("newest line missing")
	}

	// The byte cap keeps the newest lines.
	out = ScrubLogs([]string{"aaaa", "bbbb", "cccc"}, 10, 10)
	if strings.Join(out, ",") != "bbbb,cccc" {
		t.Errorf("byte cap: %v", out)
	}
}
