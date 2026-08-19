package tools

import (
	"fmt"
	"net/url"
	"strings"
	"unicode/utf16"

	"github.com/gotd/td/tg"
)

const maxLinksPerMessage = 20

type telegramLink struct {
	Label string
	URL   string
}

func formatMessageLinks(msg *tg.Message) string {
	links := extractMessageLinks(msg)
	if len(links) == 0 {
		return ""
	}
	parts := make([]string, 0, len(links))
	for _, link := range links {
		if link.Label == "" || link.Label == link.URL {
			parts = append(parts, link.URL)
		} else {
			parts = append(parts, fmt.Sprintf("%s -> %s", link.Label, link.URL))
		}
	}
	return "[links: " + strings.Join(parts, " | ") + "]"
}

func extractMessageLinks(msg *tg.Message) []telegramLink {
	if msg == nil {
		return nil
	}
	seen := make(map[string]struct{})
	links := make([]telegramLink, 0)
	add := func(label, rawURL string) {
		if len(links) >= maxLinksPerMessage {
			return
		}
		rawURL = strings.TrimSpace(rawURL)
		if len(rawURL) > 2048 || !allowedHTTPURL(rawURL) {
			return
		}
		if _, exists := seen[rawURL]; exists {
			return
		}
		seen[rawURL] = struct{}{}
		links = append(links, telegramLink{Label: strings.TrimSpace(label), URL: rawURL})
	}

	for _, entity := range msg.Entities {
		switch value := entity.(type) {
		case *tg.MessageEntityTextURL:
			add(utf16Slice(msg.Message, value.Offset, value.Length), value.URL)
		case *tg.MessageEntityURL:
			visible := utf16Slice(msg.Message, value.Offset, value.Length)
			add(visible, visible)
		}
	}
	if media, ok := msg.Media.(*tg.MessageMediaWebPage); ok {
		if page, ok := media.Webpage.(*tg.WebPage); ok {
			add(page.DisplayURL, page.URL)
		}
	}
	return links
}

func allowedHTTPURL(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return false
	}
	scheme := strings.ToLower(parsed.Scheme)
	return scheme == "https" || scheme == "http"
}

func utf16Slice(value string, offset, length int) string {
	if offset < 0 || length <= 0 {
		return ""
	}
	units := utf16.Encode([]rune(value))
	end := offset + length
	if offset > len(units) || end < offset || end > len(units) {
		return ""
	}
	return string(utf16.Decode(units[offset:end]))
}
