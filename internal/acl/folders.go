package acl

import (
	"context"
	"fmt"
	"sort"

	"github.com/cicwak/mcp-telegram/internal/config"
	"github.com/gotd/td/tg"
)

type DialogFilterAPI interface {
	MessagesGetDialogFilters(ctx context.Context) (*tg.MessagesDialogFilters, error)
}

type FolderInfo struct {
	ID            int    `json:"id"`
	Title         string `json:"title"`
	ExplicitPeers int    `json:"explicit_peers"`
	Dynamic       bool   `json:"dynamic"`
}

func ListFolders(ctx context.Context, api DialogFilterAPI) ([]FolderInfo, error) {
	result, err := api.MessagesGetDialogFilters(ctx)
	if err != nil {
		return nil, fmt.Errorf("get Telegram folders: %w", err)
	}

	infos := make([]FolderInfo, 0, len(result.Filters))
	for _, class := range result.Filters {
		switch folder := class.(type) {
		case *tg.DialogFilter:
			infos = append(infos, FolderInfo{
				ID:            folder.ID,
				Title:         folder.Title.Text,
				ExplicitPeers: explicitPeerCount(folder.PinnedPeers, folder.IncludePeers, folder.ExcludePeers),
				Dynamic:       hasDynamicRules(folder),
			})
		case *tg.DialogFilterChatlist:
			infos = append(infos, FolderInfo{
				ID:            folder.ID,
				Title:         folder.Title.Text,
				ExplicitPeers: explicitPeerCount(folder.PinnedPeers, folder.IncludePeers, nil),
			})
		}
	}
	sort.Slice(infos, func(i, j int) bool { return infos[i].ID < infos[j].ID })
	return infos, nil
}

// RulesFromFolders resolves configured Telegram folder IDs into a startup
// snapshot of explicit numeric peer rules. Dynamic category flags are rejected
// because their membership can silently expand without a config change.
func RulesFromFolders(ctx context.Context, api DialogFilterAPI, folderIDs []int) ([]config.ChatRule, error) {
	if len(folderIDs) == 0 {
		return nil, nil
	}

	result, err := api.MessagesGetDialogFilters(ctx)
	if err != nil {
		return nil, fmt.Errorf("get Telegram folders: %w", err)
	}
	wanted := make(map[int]struct{}, len(folderIDs))
	for _, id := range folderIDs {
		wanted[id] = struct{}{}
	}
	found := make(map[int]struct{}, len(folderIDs))
	allowed := make(map[string]struct{})

	for _, class := range result.Filters {
		var id int
		var include, exclude []tg.InputPeerClass
		switch folder := class.(type) {
		case *tg.DialogFilter:
			id = folder.ID
			if _, ok := wanted[id]; !ok {
				continue
			}
			if hasDynamicRules(folder) {
				return nil, fmt.Errorf("folder %d uses dynamic categories; only explicit pinned/include peers are allowed", id)
			}
			include = append(append([]tg.InputPeerClass{}, folder.PinnedPeers...), folder.IncludePeers...)
			exclude = folder.ExcludePeers
		case *tg.DialogFilterChatlist:
			id = folder.ID
			if _, ok := wanted[id]; !ok {
				continue
			}
			include = append(append([]tg.InputPeerClass{}, folder.PinnedPeers...), folder.IncludePeers...)
		default:
			continue
		}

		found[id] = struct{}{}
		folderAllowed := make(map[string]struct{})
		for _, peer := range include {
			ref, err := inputPeerRef(peer)
			if err != nil {
				return nil, fmt.Errorf("folder %d: %w", id, err)
			}
			folderAllowed[ref] = struct{}{}
		}
		for _, peer := range exclude {
			ref, err := inputPeerRef(peer)
			if err != nil {
				return nil, fmt.Errorf("folder %d exclusion: %w", id, err)
			}
			delete(folderAllowed, ref)
		}
		for ref := range folderAllowed {
			allowed[ref] = struct{}{}
		}
	}

	for _, id := range folderIDs {
		if _, ok := found[id]; !ok {
			return nil, fmt.Errorf("Telegram folder %d was not found", id)
		}
	}
	if len(allowed) == 0 {
		return nil, fmt.Errorf("configured Telegram folders contain no explicit peers")
	}

	refs := make([]string, 0, len(allowed))
	for ref := range allowed {
		refs = append(refs, ref)
	}
	sort.Strings(refs)
	rules := make([]config.ChatRule, 0, len(refs))
	for _, ref := range refs {
		rules = append(rules, config.ChatRule{Match: ref, Permissions: []config.Permission{config.PermRead}})
	}
	return rules, nil
}

func hasDynamicRules(folder *tg.DialogFilter) bool {
	return folder.Contacts || folder.NonContacts || folder.Groups || folder.Broadcasts || folder.Bots
}

func inputPeerRef(peer tg.InputPeerClass) (string, error) {
	switch p := peer.(type) {
	case *tg.InputPeerUser:
		if p.UserID <= 0 {
			return "", fmt.Errorf("invalid user ID %d", p.UserID)
		}
		return fmt.Sprintf("user:%d", p.UserID), nil
	case *tg.InputPeerChat:
		if p.ChatID <= 0 {
			return "", fmt.Errorf("invalid chat ID %d", p.ChatID)
		}
		return fmt.Sprintf("chat:%d", p.ChatID), nil
	case *tg.InputPeerChannel:
		if p.ChannelID <= 0 {
			return "", fmt.Errorf("invalid channel ID %d", p.ChannelID)
		}
		return fmt.Sprintf("channel:%d", p.ChannelID), nil
	default:
		return "", fmt.Errorf("unsupported non-numeric peer type %T", peer)
	}
}

func explicitPeerCount(groups ...[]tg.InputPeerClass) int {
	seen := make(map[string]struct{})
	for _, peers := range groups {
		for _, peer := range peers {
			if ref, err := inputPeerRef(peer); err == nil {
				seen[ref] = struct{}{}
			}
		}
	}
	return len(seen)
}
