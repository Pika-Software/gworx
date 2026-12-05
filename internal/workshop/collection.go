package workshop

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
)

// DownloadTarget describes an addon or a collection of downloadable addons.
type DownloadTarget struct {
	Item         Item
	IsCollection bool
	Members      []Item
}

type collectionMember struct {
	ID       string `json:"publishedfileid"`
	Order    int    `json:"sortorder"`
	FileType int    `json:"filetype"`
}

// ResolveDownload fetches the public Workshop item and identifies collections.
func ResolveDownload(ctx context.Context, id uint64) (DownloadTarget, error) {
	items, err := GetDetails(ctx, id)
	if err != nil {
		return DownloadTarget{}, err
	}

	children, isCollection, err := getCollection(ctx, id)
	if err != nil {
		return DownloadTarget{}, err
	}
	target := DownloadTarget{Item: items[0], IsCollection: isCollection}
	ids, err := collectionAddonIDs(ctx, children, map[uint64]bool{id: true})
	if err != nil {
		return target, err
	}
	target.Members, err = getCollectionMembers(ctx, ids)
	return target, err
}

// Steam uses file type 0 for community addons and 2 for nested collections.
const (
	workshopAddon      = 0
	workshopCollection = 2
)

func collectionAddonIDs(ctx context.Context, children []collectionMember, seen map[uint64]bool) ([]uint64, error) {
	slices.SortStableFunc(children, func(a, b collectionMember) int { return cmp.Compare(a.Order, b.Order) })
	var ids []uint64
	for _, child := range children {
		id, err := strconv.ParseUint(child.ID, 10, 64)
		if err != nil || id == 0 {
			return nil, fmt.Errorf("invalid Workshop collection member ID %q", child.ID)
		}
		if seen[id] {
			continue
		}
		seen[id] = true

		switch child.FileType {
		case workshopAddon:
			ids = append(ids, id)
		case workshopCollection:
			members, isCollection, err := getCollection(ctx, id)
			if err != nil {
				return nil, err
			}
			if !isCollection {
				continue
			}
			nested, err := collectionAddonIDs(ctx, members, seen)
			if err != nil {
				return nil, err
			}
			ids = append(ids, nested...)
		}
	}
	return ids, nil
}

func getCollection(ctx context.Context, id uint64) ([]collectionMember, bool, error) {
	form := url.Values{
		"collectioncount":     {"1"},
		"publishedfileids[0]": {strconv.FormatUint(id, 10)},
	}
	var out struct {
		Response struct {
			Result  int `json:"result"`
			Details []struct {
				ID       string             `json:"publishedfileid"`
				Result   int                `json:"result"`
				Children []collectionMember `json:"children"`
			} `json:"collectiondetails"`
		} `json:"response"`
	}
	if err := apiCall(ctx, http.MethodPost, "https://api.steampowered.com/ISteamRemoteStorage/GetCollectionDetails/v1/", form, &out); err != nil {
		return nil, false, err
	}
	res := out.Response
	if res.Result != 1 || len(res.Details) != 1 || res.Details[0].ID != form.Get("publishedfileids[0]") {
		return nil, false, fmt.Errorf("steam web api returned invalid collection details for %d", id)
	}
	details := res.Details[0]
	switch details.Result {
	case 1:
		return details.Children, true, nil
	case 9:
		return nil, false, nil
	default:
		return nil, false, fmt.Errorf("could not load Workshop collection %d (result %d)", id, details.Result)
	}
}

func getCollectionMembers(ctx context.Context, ids []uint64) ([]Item, error) {
	var members []Item
	for batch := range slices.Chunk(ids, 100) {
		details, err := getPublishedFileDetails(ctx, batch)
		if err != nil {
			return nil, err
		}

		available := make(map[uint64]apiDetails, len(details))
		for _, d := range details {
			id, err := strconv.ParseUint(d.PublishedFileID, 10, 64)
			if err == nil {
				available[id] = d
			}
		}
		for _, id := range batch {
			d := available[id]
			if d.ConsumerAppID != 0 && d.ConsumerAppID != AppID {
				continue
			}
			item := Item{ID: id}
			if d.Result == 1 {
				item = d.item()
			}
			members = append(members, item)
		}
	}
	return members, nil
}
