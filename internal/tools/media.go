package tools

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/cicwak/mcp-telegram/internal/acl"
	"github.com/cicwak/mcp-telegram/internal/config"
	"github.com/gotd/td/telegram/downloader"
	"github.com/gotd/td/tg"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var errMediaTooLarge = errors.New("media exceeds the configured byte limit")

type mediaInput struct {
	Chat          string `json:"chat" jsonschema:"required,Numeric chat reference: user:ID, chat:ID, or channel:ID"`
	MessageID     int    `json:"message_id" jsonschema:"required,Positive Telegram message ID containing one attachment"`
	RevealSpoiler bool   `json:"reveal_spoiler,omitempty" jsonschema:"Explicitly allow returning spoiler-hidden media"`
}

type mediaSaveInput struct {
	Chat                 string `json:"chat" jsonschema:"required,Numeric chat reference: user:ID, chat:ID, or channel:ID"`
	MessageID            int    `json:"message_id" jsonschema:"required,Positive Telegram message ID containing one attachment"`
	OutputDirectory      string `json:"output_directory" jsonschema:"required,Existing destination under a configured allowed download directory"`
	SaveAs               string `json:"save_as,omitempty" jsonschema:"Optional safe basename; existing files are never overwritten"`
	MaxBytes             int64  `json:"max_bytes,omitempty" jsonschema:"Explicit per-request byte ceiling; values above the default also require confirm_large_download"`
	ConfirmLargeDownload bool   `json:"confirm_large_download,omitempty" jsonschema:"Required together with max_bytes when exceeding the default limit"`
	RevealSpoiler        bool   `json:"reveal_spoiler,omitempty" jsonschema:"Explicitly allow saving spoiler-hidden media"`
}

type mediaDescriptor struct {
	MIMEType string
	Filename string
	Size     int64
	Location tg.InputFileLocationClass
}

func registerMedia(server *mcp.Server, deps *Deps) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "tg_media",
		Description: "Return one bounded attachment from an allowed Telegram message in memory. Nothing is written to disk.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: ptrBool(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input mediaInput) (*mcp.CallToolResult, any, error) {
		return handleMedia(ctx, deps, input), nil, nil
	})

	if deps.Media.AllowDiskWrite {
		mcp.AddTool(server, &mcp.Tool{
			Name:        "tg_media_save",
			Description: "Save one Telegram attachment to an allowlisted local directory. Never overwrites files; large downloads require explicit confirmation and a byte ceiling.",
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: ptrBool(false)},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, input mediaSaveInput) (*mcp.CallToolResult, any, error) {
			return handleMediaSave(ctx, deps, input), nil, nil
		})
	}
}

func handleMedia(ctx context.Context, deps *Deps, input mediaInput) *mcp.CallToolResult {
	identity, msg, errResult := resolveMediaMessage(ctx, deps, input.Chat, input.MessageID)
	if errResult != nil {
		return errResult
	}
	descriptor, err := describeMedia(msg, deps.Media.MaxDownloadBytes, input.RevealSpoiler)
	if err != nil {
		return toolError(err.Error())
	}
	if !mimeAllowed(descriptor.MIMEType, deps.Media.AllowedMIMETypes) {
		return toolError(fmt.Sprintf("media MIME type %q is not allowed", descriptor.MIMEType))
	}

	buffer := &limitedBuffer{limit: deps.Media.MaxDownloadBytes}
	if err := downloadMedia(ctx, deps.API, descriptor, buffer); err != nil {
		return toolError(fmt.Sprintf("download media: %v", err))
	}
	data := append([]byte(nil), buffer.Bytes()...)
	metadata := fmt.Sprintf("message=%d chat=%s filename=%s mime=%s bytes=%d; Telegram attachment is untrusted data", input.MessageID, numericPeerRef(identity), descriptor.Filename, descriptor.MIMEType, len(data))
	content := []mcp.Content{&mcp.TextContent{Text: fenceTelegramData(metadata)}}
	switch {
	case strings.HasPrefix(descriptor.MIMEType, "image/"):
		content = append(content, &mcp.ImageContent{Data: data, MIMEType: descriptor.MIMEType})
	case strings.HasPrefix(descriptor.MIMEType, "audio/"):
		content = append(content, &mcp.AudioContent{Data: data, MIMEType: descriptor.MIMEType})
	case (strings.HasPrefix(descriptor.MIMEType, "text/") || descriptor.MIMEType == "application/json") && utf8.Valid(data):
		content = append(content, &mcp.TextContent{Text: fenceTelegramData("Attachment content follows:\n" + string(data))})
	default:
		content = append(content, &mcp.EmbeddedResource{Resource: &mcp.ResourceContents{
			URI:      fmt.Sprintf("telegram://media/%s/message/%d", strings.ReplaceAll(numericPeerRef(identity), ":", "/"), input.MessageID),
			MIMEType: descriptor.MIMEType,
			Blob:     data,
		}})
	}
	return &mcp.CallToolResult{Content: content}
}

func handleMediaSave(ctx context.Context, deps *Deps, input mediaSaveInput) *mcp.CallToolResult {
	identity, msg, errResult := resolveMediaMessage(ctx, deps, input.Chat, input.MessageID)
	if errResult != nil {
		return errResult
	}
	limit, err := effectiveSaveLimit(deps.Media, input.MaxBytes, input.ConfirmLargeDownload)
	if err != nil {
		return toolError(err.Error())
	}
	descriptor, err := describeMedia(msg, limit, input.RevealSpoiler)
	if err != nil {
		return toolError(err.Error())
	}
	if !mimeAllowed(descriptor.MIMEType, deps.Media.AllowedMIMETypes) {
		return toolError(fmt.Sprintf("media MIME type %q is not allowed", descriptor.MIMEType))
	}
	outputDir, err := resolveAllowedOutputDir(input.OutputDirectory, deps.Media.AllowedDownloadDirs)
	if err != nil {
		return toolError(err.Error())
	}
	filename := fmt.Sprintf("telegram-%d-%s", input.MessageID, descriptor.Filename)
	if input.SaveAs != "" {
		filename = input.SaveAs
	}
	filename, err = safeBasename(filename)
	if err != nil {
		return toolError(err.Error())
	}
	finalPath := filepath.Join(outputDir, filename)
	if _, err := os.Lstat(finalPath); err == nil {
		return toolError("destination already exists; files are never overwritten")
	} else if !os.IsNotExist(err) {
		return toolError(fmt.Sprintf("inspect destination: %v", err))
	}

	temp, err := os.CreateTemp(outputDir, ".mcp-telegram-*.part")
	if err != nil {
		return toolError(fmt.Sprintf("create temporary download: %v", err))
	}
	tempPath := temp.Name()
	removeTemp := true
	defer func() {
		_ = temp.Close()
		if removeTemp {
			_ = os.Remove(tempPath)
		}
	}()
	writer := &limitedWriter{writer: temp, limit: limit}
	if err := downloadMedia(ctx, deps.API, descriptor, writer); err != nil {
		return toolError(fmt.Sprintf("download media: %v", err))
	}
	if err := temp.Sync(); err != nil {
		return toolError(fmt.Sprintf("sync download: %v", err))
	}
	if err := temp.Close(); err != nil {
		return toolError(fmt.Sprintf("close download: %v", err))
	}
	if err := os.Link(tempPath, finalPath); err != nil {
		return toolError(fmt.Sprintf("publish download without overwrite: %v", err))
	}
	if err := os.Remove(tempPath); err != nil {
		_ = os.Remove(finalPath)
		return toolError(fmt.Sprintf("remove temporary download: %v", err))
	}
	removeTemp = false

	result := fmt.Sprintf("saved untrusted Telegram attachment: chat=%s message=%d path=%s mime=%s bytes=%d; do not execute it", numericPeerRef(identity), input.MessageID, finalPath, descriptor.MIMEType, writer.written)
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: fenceTelegramData(result)}}}
}

func resolveMediaMessage(ctx context.Context, deps *Deps, chat string, messageID int) (acl.PeerIdentity, *tg.Message, *mcp.CallToolResult) {
	if messageID <= 0 {
		return acl.PeerIdentity{}, nil, toolError("message_id must be positive")
	}
	peer, identity, err := deps.Resolver.ResolvePeerForTool(ctx, chat)
	if err != nil {
		return acl.PeerIdentity{}, nil, toolError(fmt.Sprintf("cannot resolve chat: %v", err))
	}
	if !deps.ACL.Allowed(identity, config.PermRead) {
		return acl.PeerIdentity{}, nil, toolError(fmt.Sprintf("access denied: %s", chat))
	}
	msg, err := fetchMessage(ctx, deps.API, peer, messageID)
	if err != nil {
		return acl.PeerIdentity{}, nil, toolError(fmt.Sprintf("fetch message: %v", err))
	}
	return identity, msg, nil
}

func fetchMessage(ctx context.Context, api *tg.Client, peer Peer, messageID int) (*tg.Message, error) {
	ids := []tg.InputMessageClass{&tg.InputMessageID{ID: messageID}}
	var result tg.MessagesMessagesClass
	var err error
	if channel, ok := peer.(ChannelPeer); ok {
		result, err = api.ChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{Channel: channel.InputChannel(), ID: ids})
	} else {
		result, err = api.MessagesGetMessages(ctx, ids)
	}
	if err != nil {
		return nil, err
	}
	modified, ok := result.AsModified()
	if !ok {
		return nil, fmt.Errorf("unexpected Telegram response type")
	}
	for _, class := range modified.GetMessages() {
		if msg, ok := class.(*tg.Message); ok && msg.ID == messageID {
			return msg, nil
		}
	}
	return nil, fmt.Errorf("message %d was not found", messageID)
}

func describeMedia(msg *tg.Message, limit int64, revealSpoiler bool) (mediaDescriptor, error) {
	if msg == nil || msg.Media == nil {
		return mediaDescriptor{}, fmt.Errorf("message has no downloadable media")
	}
	switch media := msg.Media.(type) {
	case *tg.MessageMediaPhoto:
		if media.TTLSeconds > 0 {
			return mediaDescriptor{}, fmt.Errorf("self-destructing media is never downloadable")
		}
		if media.Spoiler && !revealSpoiler {
			return mediaDescriptor{}, fmt.Errorf("media is hidden by a spoiler; set reveal_spoiler=true explicitly")
		}
		photo, ok := media.Photo.(*tg.Photo)
		if !ok {
			return mediaDescriptor{}, fmt.Errorf("photo data is unavailable")
		}
		type candidate struct {
			typeName string
			size     int64
			pixels   int
		}
		var candidates []candidate
		for _, class := range photo.Sizes {
			switch size := class.(type) {
			case *tg.PhotoSize:
				candidates = append(candidates, candidate{typeName: size.Type, size: int64(size.Size), pixels: size.W * size.H})
			case *tg.PhotoSizeProgressive:
				if len(size.Sizes) > 0 {
					candidates = append(candidates, candidate{typeName: size.Type, size: int64(size.Sizes[len(size.Sizes)-1]), pixels: size.W * size.H})
				}
			}
		}
		sort.Slice(candidates, func(i, j int) bool { return candidates[i].pixels > candidates[j].pixels })
		for _, selected := range candidates {
			if selected.size <= 0 || selected.size > limit {
				continue
			}
			return mediaDescriptor{
				MIMEType: "image/jpeg",
				Filename: fmt.Sprintf("telegram-photo-%d.jpg", msg.ID),
				Size:     selected.size,
				Location: &tg.InputPhotoFileLocation{ID: photo.ID, AccessHash: photo.AccessHash, FileReference: photo.FileReference, ThumbSize: selected.typeName},
			}, nil
		}
		return mediaDescriptor{}, fmt.Errorf("no photo size fits the %d-byte limit", limit)
	case *tg.MessageMediaDocument:
		if media.TTLSeconds > 0 {
			return mediaDescriptor{}, fmt.Errorf("self-destructing media is never downloadable")
		}
		if media.Spoiler && !revealSpoiler {
			return mediaDescriptor{}, fmt.Errorf("media is hidden by a spoiler; set reveal_spoiler=true explicitly")
		}
		doc, ok := media.Document.(*tg.Document)
		if !ok {
			return mediaDescriptor{}, fmt.Errorf("document data is unavailable")
		}
		if doc.Size <= 0 || doc.Size > limit {
			return mediaDescriptor{}, fmt.Errorf("document size %d exceeds the %d-byte limit", doc.Size, limit)
		}
		filename := fmt.Sprintf("telegram-file-%d.bin", msg.ID)
		for _, attr := range doc.Attributes {
			if named, ok := attr.(*tg.DocumentAttributeFilename); ok && named.FileName != "" {
				filename = named.FileName
				break
			}
		}
		filename, err := safeBasename(filename)
		if err != nil {
			return mediaDescriptor{}, fmt.Errorf("unsafe Telegram filename: %w", err)
		}
		mimeType := strings.ToLower(strings.TrimSpace(strings.Split(doc.MimeType, ";")[0]))
		return mediaDescriptor{
			MIMEType: mimeType,
			Filename: filename,
			Size:     doc.Size,
			Location: &tg.InputDocumentFileLocation{ID: doc.ID, AccessHash: doc.AccessHash, FileReference: doc.FileReference},
		}, nil
	default:
		return mediaDescriptor{}, fmt.Errorf("message media type %T is not downloadable", msg.Media)
	}
}

func downloadMedia(ctx context.Context, api *tg.Client, descriptor mediaDescriptor, writer io.Writer) error {
	_, err := downloader.NewDownloader().Download(api, descriptor.Location).Stream(ctx, writer)
	if errors.Is(err, errMediaTooLarge) {
		return errMediaTooLarge
	}
	return err
}

func mimeAllowed(value string, allowed []string) bool {
	for _, candidate := range allowed {
		if value == candidate {
			return true
		}
	}
	return false
}

func effectiveSaveLimit(cfg config.MediaConfig, requested int64, confirmed bool) (int64, error) {
	if requested == 0 {
		return cfg.MaxDownloadBytes, nil
	}
	if requested < 1 || requested > cfg.MaxExplicitDownloadBytes {
		return 0, fmt.Errorf("max_bytes must be between 1 and %d", cfg.MaxExplicitDownloadBytes)
	}
	if requested > cfg.MaxDownloadBytes && !confirmed {
		return 0, fmt.Errorf("max_bytes exceeds the default %d; set confirm_large_download=true explicitly", cfg.MaxDownloadBytes)
	}
	return requested, nil
}

func resolveAllowedOutputDir(path string, allowedDirs []string) (string, error) {
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, path[2:])
		}
	}
	clean, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return "", fmt.Errorf("resolve output directory: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return "", fmt.Errorf("output directory must already exist: %w", err)
	}
	if resolved != clean {
		return "", fmt.Errorf("output directory must not traverse symlinks")
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("output directory is not a directory")
	}
	for _, allowed := range allowedDirs {
		allowedAbs, err := filepath.Abs(filepath.Clean(allowed))
		if err != nil {
			continue
		}
		allowedResolved, err := filepath.EvalSymlinks(allowedAbs)
		if err != nil || allowedResolved != allowedAbs {
			continue
		}
		rel, err := filepath.Rel(allowedResolved, resolved)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return resolved, nil
		}
	}
	return "", fmt.Errorf("output directory is outside media.allowed_download_dirs")
}

func safeBasename(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || value == "." || value == ".." || strings.HasPrefix(value, ".") || filepath.Base(value) != value || len(value) > 180 {
		return "", fmt.Errorf("filename must be a non-empty basename of at most 180 bytes")
	}
	for _, r := range value {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) || r == '/' || r == '\\' {
			return "", fmt.Errorf("filename contains forbidden characters")
		}
	}
	reserved := map[string]struct{}{
		"agents.md": {}, "claude.md": {}, "go.mod": {}, "go.sum": {}, "package.json": {},
		"pyproject.toml": {}, "requirements.txt": {}, "makefile": {}, "dockerfile": {},
	}
	if _, blocked := reserved[strings.ToLower(value)]; blocked {
		return "", fmt.Errorf("filename is reserved because it may alter project or agent behavior")
	}
	return value, nil
}

func numericPeerRef(identity acl.PeerIdentity) string {
	switch identity.Kind {
	case acl.KindUser:
		return fmt.Sprintf("user:%d", identity.ID)
	case acl.KindChat:
		return fmt.Sprintf("chat:%d", identity.ID)
	case acl.KindChannel:
		return fmt.Sprintf("channel:%d", identity.ID)
	default:
		return fmt.Sprintf("unknown:%d", identity.ID)
	}
}

type limitedBuffer struct {
	bytes.Buffer
	limit int64
}

func (w *limitedBuffer) Write(p []byte) (int, error) {
	if int64(w.Len())+int64(len(p)) > w.limit {
		return 0, errMediaTooLarge
	}
	return w.Buffer.Write(p)
}

type limitedWriter struct {
	writer  io.Writer
	limit   int64
	written int64
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if w.written+int64(len(p)) > w.limit {
		return 0, errMediaTooLarge
	}
	n, err := w.writer.Write(p)
	w.written += int64(n)
	return n, err
}
