package dnskit

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/libdns/cloudflare"
)

// An account with more zones than one page holds: every zone is listed, not
// only the first page (Cloudflare's default page is 20).
func TestCloudflareListsEveryZonePage(t *testing.T) {
	const total = 122
	var pages []int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/zones" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			t.Errorf("Authorization = %q", got)
		}
		per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		if per == 0 {
			per = 20 // what Cloudflare does when per_page is left out
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page == 0 {
			page = 1
		}
		pages = append(pages, page)
		var result []map[string]string
		for i := (page - 1) * per; i < page*per && i < total; i++ {
			result = append(result, map[string]string{"name": fmt.Sprintf("zone%03d.example", i)})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": result})
	}))
	defer srv.Close()

	p := &cfProvider{Provider: &cloudflare.Provider{APIToken: "tok"}, base: srv.URL}
	zones, err := Zones(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if len(zones) != total {
		t.Fatalf("listed %d zones, want %d (pages asked: %v)", len(zones), total, pages)
	}
	if zones[0] != "zone000.example" || zones[total-1] != "zone121.example" {
		t.Fatalf("first %q, last %q", zones[0], zones[total-1])
	}
	if len(pages) != 3 {
		t.Fatalf("asked for pages %v, want 3 requests", pages)
	}
}

// A token Cloudflare refuses is an error, not an empty list.
func TestCloudflareZoneListingError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":9109,"message":"Invalid access token"}]}`))
	}))
	defer srv.Close()
	p := &cfProvider{Provider: &cloudflare.Provider{APIToken: "bad"}, base: srv.URL}
	if _, err := Zones(context.Background(), p); err == nil {
		t.Fatal("want an error for a refused token")
	}
}
