package tools

import (
	"testing"

	"github.com/gotd/td/tg"
)

func TestExtractMessageLinksIncludesHiddenAndUTF16VisibleLinks(t *testing.T) {
	msg := &tg.Message{
		Message: "🚀 docs and https://example.com/a",
		Entities: []tg.MessageEntityClass{
			&tg.MessageEntityTextURL{Offset: 3, Length: 4, URL: "https://hidden.example/path"},
			&tg.MessageEntityURL{Offset: 12, Length: 21},
		},
	}
	links := extractMessageLinks(msg)
	if len(links) != 2 {
		t.Fatalf("unexpected links: %+v", links)
	}
	if links[0].Label != "docs" || links[0].URL != "https://hidden.example/path" {
		t.Fatalf("hidden link mismatch: %+v", links[0])
	}
	if links[1].URL != "https://example.com/a" {
		t.Fatalf("visible link mismatch: %+v", links[1])
	}
}

func TestExtractMessageLinksRejectsUnsafeSchemesAndCredentials(t *testing.T) {
	msg := &tg.Message{Message: "bad", Entities: []tg.MessageEntityClass{
		&tg.MessageEntityTextURL{Offset: 0, Length: 3, URL: "javascript:alert(1)"},
		&tg.MessageEntityTextURL{Offset: 0, Length: 3, URL: "https://user:pass@example.com/"},
	}}
	if links := extractMessageLinks(msg); len(links) != 0 {
		t.Fatalf("unsafe links survived: %+v", links)
	}
}

func TestExtractMessageLinksIncludesWebPageURL(t *testing.T) {
	msg := &tg.Message{Media: &tg.MessageMediaWebPage{Webpage: &tg.WebPage{URL: "https://example.com/full", DisplayURL: "example.com"}}}
	links := extractMessageLinks(msg)
	if len(links) != 1 || links[0].URL != "https://example.com/full" {
		t.Fatalf("unexpected webpage links: %+v", links)
	}
}
