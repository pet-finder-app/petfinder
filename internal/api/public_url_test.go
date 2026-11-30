package api

import (
	"net/http/httptest"
	"testing"
)

func TestChatSocketURLHonorsForwardedProto(t *testing.T) {
	t.Setenv("PUBLIC_API_URL", "")
	r := httptest.NewRequest("POST", "http://api.example.com/v1/conversations/x/ws-ticket", nil)
	r.Host = "api.example.com"
	if got := chatSocketURL(r, "abc"); got != "ws://api.example.com/v1/conversations/abc/ws" {
		t.Fatalf("plain request: %s", got)
	}
	r.Header.Set("X-Forwarded-Proto", "https")
	if got := chatSocketURL(r, "abc"); got != "wss://api.example.com/v1/conversations/abc/ws" {
		t.Fatalf("forwarded https: %s", got)
	}
	if got := mediaURL(r, "m"); got != "https://api.example.com/v1/media/m" {
		t.Fatalf("forwarded media: %s", got)
	}
	t.Setenv("PUBLIC_API_URL", "https://public.example.com/")
	if got := chatSocketURL(r, "abc"); got != "wss://public.example.com/v1/conversations/abc/ws" {
		t.Fatalf("configured: %s", got)
	}
}
