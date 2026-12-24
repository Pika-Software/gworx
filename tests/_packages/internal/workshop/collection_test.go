package workshop

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestResolveDownloadAddon(t *testing.T) {
	serveDownloadDetails(t, map[string]string{
		"GetPublishedFileDetails:42": `{"response":{"publishedfiledetails":[{"publishedfileid":"42","result":1,"consumer_app_id":4000,"title":"Test addon"}]}}`,
		"GetCollectionDetails:42":    `{"response":{"result":1,"resultcount":0,"collectiondetails":[{"publishedfileid":"42","result":9}]}}`,
	})

	target, err := ResolveDownload(t.Context(), 42)
	if err != nil {
		t.Fatal(err)
	}
	if target.Item.ID != 42 || target.Item.Title != "Test addon" || target.IsCollection || len(target.Members) != 0 {
		t.Fatalf("expected a single addon, got %+v", target)
	}
}

func serveDownloadDetails(t *testing.T, fixtures map[string]string) {
	t.Helper()
	oldClient := httpClient
	t.Cleanup(func() { httpClient = oldClient })
	httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		method := strings.Split(r.URL.Path, "/")[2]
		key := method + ":" + r.Form.Get("publishedfileids[0]")
		fixture, ok := fixtures[key]
		if !ok {
			t.Fatalf("unexpected Steam API request %s", key)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(fixture))}, nil
	})}
}

func TestResolveDownloadCollection(t *testing.T) {
	serveDownloadDetails(t, map[string]string{
		"GetPublishedFileDetails:42": `{"response":{"publishedfiledetails":[{"publishedfileid":"42","result":1,"consumer_app_id":4000,"title":"Test collection"}]}}`,
		"GetCollectionDetails:42":    `{"response":{"result":1,"collectiondetails":[{"publishedfileid":"42","result":1,"children":[{"publishedfileid":"52","sortorder":1,"filetype":0},{"publishedfileid":"51","sortorder":0,"filetype":0},{"publishedfileid":"53","sortorder":2,"filetype":0}]}]}}`,
		"GetPublishedFileDetails:51": `{"response":{"publishedfiledetails":[{"publishedfileid":"52","result":9},{"publishedfileid":"51","result":1,"consumer_app_id":4000,"title":"First addon"},{"publishedfileid":"53","result":1,"consumer_app_id":440}]}}`,
	})

	target, err := ResolveDownload(t.Context(), 42)
	if err != nil {
		t.Fatal(err)
	}
	if target.Item.Title != "Test collection" || !target.IsCollection || len(target.Members) != 2 {
		t.Fatalf("expected a collection with two addons, got %+v", target)
	}
	if first, second := target.Members[0], target.Members[1]; first.ID != 51 || first.Title != "First addon" || second.ID != 52 {
		t.Fatalf("expected titled members in collection order with ID fallback, got %+v", target.Members)
	}
}

func TestResolveDownloadNestedCollection(t *testing.T) {
	serveDownloadDetails(t, map[string]string{
		"GetPublishedFileDetails:42": `{"response":{"publishedfiledetails":[{"publishedfileid":"42","result":1,"consumer_app_id":4000}]}}`,
		"GetCollectionDetails:42":    `{"response":{"result":1,"collectiondetails":[{"publishedfileid":"42","result":1,"children":[{"publishedfileid":"43","sortorder":0,"filetype":2},{"publishedfileid":"52","sortorder":1,"filetype":0},{"publishedfileid":"43","sortorder":2,"filetype":2}]}]}}`,
		"GetCollectionDetails:43":    `{"response":{"result":1,"collectiondetails":[{"publishedfileid":"43","result":1,"children":[{"publishedfileid":"51","sortorder":0,"filetype":0},{"publishedfileid":"42","sortorder":1,"filetype":2},{"publishedfileid":"52","sortorder":2,"filetype":0}]}]}}`,
		"GetPublishedFileDetails:51": `{"response":{"publishedfiledetails":[{"publishedfileid":"51","result":1,"title":"Nested addon"},{"publishedfileid":"52","result":1,"title":"Shared addon"}]}}`,
	})

	target, err := ResolveDownload(t.Context(), 42)
	if err != nil {
		t.Fatal(err)
	}
	if len(target.Members) != 2 || target.Members[0].ID != 51 || target.Members[1].ID != 52 {
		t.Fatalf("expected unique addons in depth-first collection order, got %+v", target.Members)
	}
}

func TestResolveDownloadRetainsCollectionOnNestedLookupFailure(t *testing.T) {
	serveDownloadDetails(t, map[string]string{
		"GetPublishedFileDetails:42": `{"response":{"publishedfiledetails":[{"publishedfileid":"42","result":1,"consumer_app_id":4000,"title":"Test collection"}]}}`,
		"GetCollectionDetails:42":    `{"response":{"result":1,"collectiondetails":[{"publishedfileid":"42","result":1,"children":[{"publishedfileid":"43","filetype":2}]}]}}`,
		"GetCollectionDetails:43":    `{"response":{"result":1,"collectiondetails":[{"publishedfileid":"43","result":2}]}}`,
	})

	target, err := ResolveDownload(t.Context(), 42)
	if err == nil || !target.IsCollection || target.Item.Title != "Test collection" {
		t.Fatalf("expected known collection details and a nested lookup error, got %+v, %v", target, err)
	}
}
