package service

import (
	"net"
	"strings"
	"testing"
	"time"
)

func TestSignVerifyRoundTrip(t *testing.T) {
	body := []byte(`{"type":"event.raw"}`)
	now := time.Unix(1_800_000_000, 0)
	header := Sign("whsec_test", now.Unix(), body)

	if err := Verify("whsec_test", header, body, now, 5*time.Minute); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}
}

func TestVerifyRejectsTamperedBodyWrongSecretAndStaleTimestamp(t *testing.T) {
	body := []byte(`{"amount":"10"}`)
	now := time.Unix(1_800_000_000, 0)
	header := Sign("whsec_test", now.Unix(), body)

	cases := map[string]struct {
		secret string
		body   []byte
		at     time.Time
	}{
		"tampered body": {"whsec_test", []byte(`{"amount":"99"}`), now},
		"wrong secret":  {"whsec_other", body, now},
		"stale":         {"whsec_test", body, now.Add(10 * time.Minute)},
		"future":        {"whsec_test", body, now.Add(-10 * time.Minute)},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if err := Verify(tc.secret, header, tc.body, tc.at, 5*time.Minute); err == nil {
				t.Fatal("expected signature rejection")
			}
		})
	}
}

func TestVerifyRejectsMalformedHeader(t *testing.T) {
	for _, h := range []string{"", "t=abc,v1=00", "v1=deadbeef", "t=1"} {
		if err := Verify("s", h, []byte("{}"), time.Unix(1, 0), time.Minute); err == nil {
			t.Fatalf("header %q accepted", h)
		}
	}
}

func TestIsPrivateIP(t *testing.T) {
	private := []string{"127.0.0.1", "10.1.2.3", "192.168.0.5", "172.16.9.9", "169.254.1.1", "0.0.0.0", "100.64.0.1", "::1", "fe80::1", "fc00::1"}
	public := []string{"8.8.8.8", "1.1.1.1", "2606:4700:4700::1111"}
	for _, s := range private {
		if !isPrivateIP(net.ParseIP(s)) {
			t.Errorf("%s should be private", s)
		}
	}
	for _, s := range public {
		if isPrivateIP(net.ParseIP(s)) {
			t.Errorf("%s should be public", s)
		}
	}
}

func TestRetryDelayScheduleEndsAtMaxAttempts(t *testing.T) {
	if RetryDelay(1) != 10*time.Second {
		t.Fatalf("first retry = %v", RetryDelay(1))
	}
	if RetryDelay(100) != time.Hour {
		t.Fatalf("last retry = %v", RetryDelay(100))
	}
	if !strings.HasPrefix(SignatureHeader, "X-Naralabs") {
		t.Fatalf("signature header = %q", SignatureHeader)
	}
}
