package tools

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/cicwak/mcp-telegram/internal/config"
	"github.com/gotd/td/telegram/message/peer"
	"github.com/gotd/td/telegram/query/messages"
	"github.com/gotd/td/tg"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type historyInput struct {
	Chat     string `json:"chat" jsonschema:"required,Numeric chat reference: user:ID, chat:ID, or channel:ID"`
	Limit    int    `json:"limit,omitempty" jsonschema:"Max messages to return (default from config)"`
	OffsetID int    `json:"offset_id,omitempty" jsonschema:"Message ID to start from for pagination"`
	Since    string `json:"since,omitempty" jsonschema:"Read messages from this date (format: 2006-01-02 or 2006-01-02 15:04)"`
	Until    string `json:"until,omitempty" jsonschema:"Read messages until this date (format: 2006-01-02 or 2006-01-02 15:04)"`
}

var dateFormats = []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"}

func parseDate(s string) (time.Time, error) {
	for _, f := range dateFormats {
		if t, err := time.ParseInLocation(f, s, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid date %q, expected format: 2006-01-02, 2006-01-02 15:04, or 2006-01-02 15:04:05", s)
}

func registerHistory(server *mcp.Server, deps *Deps) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "tg_history",
		Description: "Get text history and media labels from an allowed Telegram chat. Media is never downloaded.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: ptrBool(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input historyInput) (*mcp.CallToolResult, any, error) {
		peer, identity, err := deps.Resolver.ResolvePeerForTool(ctx, input.Chat)
		if err != nil {
			return toolError(fmt.Sprintf("cannot resolve chat: %v", err)), nil, nil
		}
		if !deps.ACL.Allowed(identity, config.PermRead) {
			return toolError(fmt.Sprintf("access denied: %s", input.Chat)), nil, nil
		}

		var sinceTime, untilTime time.Time
		if input.Since != "" {
			sinceTime, err = parseDate(input.Since)
			if err != nil {
				return toolError(err.Error()), nil, nil
			}
		}
		if input.Until != "" {
			untilTime, err = parseDate(input.Until)
			if err != nil {
				return toolError(err.Error()), nil, nil
			}
			if len(input.Until) == 10 {
				untilTime = untilTime.Add(24*time.Hour - time.Second)
			}
		}

		limit := input.Limit
		if limit <= 0 || limit > deps.Limits.MaxMessagesPerRequest {
			limit = deps.Limits.MaxMessagesPerRequest
		}
		qb := messages.NewQueryBuilder(deps.API).GetHistory(peer.InputPeer()).BatchSize(limit)
		if input.OffsetID > 0 {
			qb = qb.OffsetID(input.OffsetID)
		}
		if !untilTime.IsZero() && input.OffsetID == 0 {
			qb = qb.OffsetDate(int(untilTime.Unix()) + 1)
		}

		iter := qb.Iter()
		var lines []string
		lastID := 0
		for iter.Next(ctx) {
			if len(lines) >= limit {
				break
			}
			elem := iter.Value()
			msg, ok := elem.Msg.(*tg.Message)
			if !ok {
				continue
			}
			msgTime := time.Unix(int64(msg.Date), 0).In(time.Local)
			if !sinceTime.IsZero() && msgTime.Before(sinceTime) {
				break
			}
			if !untilTime.IsZero() && msgTime.After(untilTime) {
				continue
			}
			text := msg.Message
			if media := mediaLabel(msg.Media, deps.Media.Enabled); media != "" {
				if text != "" {
					text += " "
				}
				text += media
			}
			if text == "" {
				text = "[empty]"
			}
			if links := formatMessageLinks(msg); links != "" {
				text += " " + links
			}
			lines = append(lines, fmt.Sprintf("[%d] %s (%s): %s", msg.ID, resolveFromName(msg, elem.Peer, elem.Entities), msgTime.Format("2006-01-02 15:04"), text))
			lastID = msg.ID
		}
		if err := iter.Err(); err != nil {
			return toolError(fmt.Sprintf("failed to fetch history: %v", err)), nil, nil
		}
		if len(lines) == 0 {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "No messages found."}}}, nil, nil
		}
		result := strings.Join(lines, "\n")
		if len(lines) == limit && lastID > 0 {
			result += fmt.Sprintf("\n\n[Use offset_id=%d to load older messages]", lastID)
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: fenceTelegramData(result)}}}, nil, nil
	})
}

func mediaLabel(media tg.MessageMediaClass, enabled bool) string {
	suffix := "; download disabled"
	if enabled {
		suffix = "; use tg_media with this message ID"
	}
	switch m := media.(type) {
	case nil:
		return ""
	case *tg.MessageMediaPhoto:
		return "[photo" + suffix + "]"
	case *tg.MessageMediaDocument:
		if doc, ok := m.Document.AsNotEmpty(); ok {
			return "[" + classifyDocument(doc) + suffix + "]"
		}
		return "[document" + suffix + "]"
	case *tg.MessageMediaGeo:
		return "[location]"
	case *tg.MessageMediaContact:
		return "[contact]"
	case *tg.MessageMediaWebPage:
		return "[webpage]"
	case *tg.MessageMediaPoll:
		return "[poll]"
	case *tg.MessageMediaVenue:
		return "[venue]"
	case *tg.MessageMediaGeoLive:
		return "[live location]"
	case *tg.MessageMediaDice:
		return "[dice]"
	default:
		return "[media" + suffix + "]"
	}
}

func classifyDocument(doc *tg.Document) string {
	for _, attr := range doc.Attributes {
		switch v := attr.(type) {
		case *tg.DocumentAttributeVideo:
			return "video"
		case *tg.DocumentAttributeAudio:
			if v.Voice {
				return "voice"
			}
			return "audio"
		}
	}
	return "document"
}

func resolveFromName(msg *tg.Message, dialogPeer tg.InputPeerClass, entities peer.Entities) string {
	fromID := msg.FromID
	if fromID == nil {
		switch p := dialogPeer.(type) {
		case *tg.InputPeerUser:
			fromID = &tg.PeerUser{UserID: p.UserID}
		case *tg.InputPeerChannel:
			fromID = &tg.PeerChannel{ChannelID: p.ChannelID}
		case *tg.InputPeerChat:
			fromID = &tg.PeerChat{ChatID: p.ChatID}
		}
	}
	switch from := fromID.(type) {
	case *tg.PeerUser:
		if u, ok := entities.User(from.UserID); ok {
			name := u.FirstName
			if u.LastName != "" {
				name += " " + u.LastName
			}
			return name
		}
		return fmt.Sprintf("user:%d", from.UserID)
	case *tg.PeerChat:
		if c, ok := entities.Chat(from.ChatID); ok {
			return c.Title
		}
		return fmt.Sprintf("chat:%d", from.ChatID)
	case *tg.PeerChannel:
		if ch, ok := entities.Channel(from.ChannelID); ok {
			return ch.Title
		}
		return fmt.Sprintf("channel:%d", from.ChannelID)
	default:
		return "unknown"
	}
}
