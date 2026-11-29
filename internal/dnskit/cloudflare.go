package dnskit

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/libdns/cloudflare"
	"github.com/libdns/libdns"
)

// cfZonesPerPage is how many zones one listing request asks for (Cloudflare allows 50).
const cfZonesPerPage = 50

// cfProvider is the libdns Cloudflare provider with a zone listing that reads
// every page. The library's own ListZones asks once and Cloudflare answers
// with the first 20 zones only, so an account with more hid the rest from the
// box: a domain bought as the 21st never became ready.
type cfProvider struct {
	*cloudflare.Provider
	base string // API root; empty means CloudflareAPI
}

// ListZones lists every zone the token reaches, page by page.
func (p *cfProvider) ListZones(ctx context.Context) ([]libdns.Zone, error) {
	base := strings.TrimSuffix(p.base, "/")
	if base == "" {
		base = CloudflareAPI
	}
	// The box never sets the library's client; when a caller did set a real
	// one, use it. Otherwise cfCall's own client, which has a timeout.
	hc, _ := p.HTTPClient.(*http.Client)
	if hc == http.DefaultClient {
		hc = nil
	}
	var out []libdns.Zone
	for page := 1; page <= 200; page++ {
		var zs []struct {
			Name string `json:"name"`
		}
		u := base + "/zones?per_page=" + strconv.Itoa(cfZonesPerPage) + "&page=" + strconv.Itoa(page)
		if _, err := cfCall(ctx, hc, p.APIToken, http.MethodGet, u, nil, &zs, ""); err != nil {
			return nil, err
		}
		for _, z := range zs {
			out = append(out, libdns.Zone{Name: z.Name + "."})
		}
		if len(zs) < cfZonesPerPage {
			break
		}
	}
	return out, nil
}
