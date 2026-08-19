package tools

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/cicwak/mcp-telegram/internal/config"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
)

func TestFetchMessageUsesChannelScopedAPI(t *testing.T) {
	var captured *tg.ChannelsGetMessagesRequest
	api := mockTgClient(func(_ context.Context, input bin.Encoder, output bin.Decoder) error {
		if request, ok := input.(*tg.ChannelsGetMessagesRequest); ok {
			captured = request
		}
		if box, ok := output.(*tg.MessagesMessagesBox); ok {
			box.Messages = &tg.MessagesMessages{Messages: []tg.MessageClass{&tg.Message{ID: 42}}}
		}
		return nil
	})
	peer := &mockChannelPeer{inputPeer: &tg.InputPeerChannel{ChannelID: 7}, inputChannel: &tg.InputChannel{ChannelID: 7, AccessHash: 8}}
	msg, err := fetchMessage(context.Background(), api, peer, 42)
	if err != nil || msg.ID != 42 || captured == nil || len(captured.ID) != 1 {
		t.Fatalf("channel fetch failed: msg=%+v request=%+v err=%v", msg, captured, err)
	}
}

func TestFetchMessageUsesGeneralAPIForNonChannel(t *testing.T) {
	var captured bool
	api := mockTgClient(func(_ context.Context, input bin.Encoder, output bin.Decoder) error {
		if _, ok := input.(*tg.MessagesGetMessagesRequest); ok {
			captured = true
		}
		if box, ok := output.(*tg.MessagesMessagesBox); ok {
			box.Messages = &tg.MessagesMessages{Messages: []tg.MessageClass{&tg.Message{ID: 17}}}
		}
		return nil
	})
	msg, err := fetchMessage(context.Background(), api, &mockPeer{inputPeer: &tg.InputPeerUser{UserID: 7}}, 17)
	if err != nil || msg.ID != 17 || !captured {
		t.Fatalf("general fetch failed: msg=%+v captured=%v err=%v", msg, captured, err)
	}
}

func TestDescribeMediaSelectsLargestPhotoWithinLimit(t *testing.T) {
	msg := &tg.Message{ID: 9, Media: &tg.MessageMediaPhoto{Photo: &tg.Photo{
		ID: 1, AccessHash: 2, Sizes: []tg.PhotoSizeClass{
			&tg.PhotoSize{Type: "m", W: 320, H: 320, Size: 1000},
			&tg.PhotoSize{Type: "x", W: 1280, H: 1280, Size: 5000},
		},
	}}}
	descriptor, err := describeMedia(msg, 2000, false)
	if err != nil {
		t.Fatal(err)
	}
	location, ok := descriptor.Location.(*tg.InputPhotoFileLocation)
	if !ok || location.ThumbSize != "m" || descriptor.MIMEType != "image/jpeg" {
		t.Fatalf("unexpected descriptor: %+v", descriptor)
	}
}

func TestDescribeMediaRejectsOversizeAndProtectedMedia(t *testing.T) {
	doc := &tg.Document{Size: 5000, MimeType: "application/pdf"}
	if _, err := describeMedia(&tg.Message{Media: &tg.MessageMediaDocument{Document: doc}}, 1000, false); err == nil {
		t.Fatal("expected oversize rejection")
	}
	if _, err := describeMedia(&tg.Message{Media: &tg.MessageMediaDocument{Document: doc, Spoiler: true}}, 10000, false); err == nil {
		t.Fatal("expected spoiler rejection")
	}
	if _, err := describeMedia(&tg.Message{Media: &tg.MessageMediaDocument{Document: doc, TTLSeconds: 1}}, 10000, true); err == nil {
		t.Fatal("expected self-destructing media rejection")
	}
}

func TestLimitedWritersFailClosed(t *testing.T) {
	buffer := &limitedBuffer{limit: 3}
	if _, err := buffer.Write([]byte("four")); !errors.Is(err, errMediaTooLarge) || buffer.Len() != 0 {
		t.Fatalf("limited buffer did not fail closed: len=%d err=%v", buffer.Len(), err)
	}
	var target bytes.Buffer
	writer := &limitedWriter{writer: &target, limit: 3}
	if _, err := writer.Write([]byte("four")); !errors.Is(err, errMediaTooLarge) || target.Len() != 0 {
		t.Fatalf("limited writer did not fail closed: len=%d err=%v", target.Len(), err)
	}
}

func TestEffectiveSaveLimitRequiresExplicitConfirmation(t *testing.T) {
	cfg := config.MediaConfig{MaxDownloadBytes: 10, MaxExplicitDownloadBytes: 100}
	if _, err := effectiveSaveLimit(cfg, 50, false); err == nil {
		t.Fatal("expected explicit confirmation requirement")
	}
	if limit, err := effectiveSaveLimit(cfg, 50, true); err != nil || limit != 50 {
		t.Fatalf("confirmed limit rejected: %d %v", limit, err)
	}
	if _, err := effectiveSaveLimit(cfg, 101, true); err == nil {
		t.Fatal("expected operator ceiling rejection")
	}
}

func TestResolveAllowedOutputDirAndBasename(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "project")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	resolvedChild, err := filepath.EvalSymlinks(child)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := resolveAllowedOutputDir(resolvedChild, []string{resolvedRoot})
	if err != nil || resolved != resolvedChild {
		t.Fatalf("allowed child rejected: %q %v", resolved, err)
	}
	if _, err := resolveAllowedOutputDir(t.TempDir(), []string{root}); err == nil {
		t.Fatal("outside directory should be rejected")
	}
	for _, name := range []string{"../x", "a/b", "..", ".env", "AGENTS.md", "bad\nname", "bad\u202ename"} {
		if _, err := safeBasename(name); err == nil {
			t.Fatalf("unsafe basename %q accepted", name)
		}
	}
}
