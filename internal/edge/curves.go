package edge

import (
	"crypto/tls"
	"slices"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/modules/caddytls"
)

// certKeyType is the key of every public certificate. Caddy's own default
// is P-256, which the browsers and NIST are moving away from.
const certKeyType = "p384"

const p384OnlyName = "tiffin_p384_only"

// tlsPolicies are the TLS connection policies: the hybrid post-quantum
// exchange (X25519MLKEM768) for every client that has it, else P-384, else
// X25519 or P-256. Go ignores the order of a curve list and, without a
// post-quantum group, takes whichever the client guessed first (X25519
// nearly always), so preferring P-384 takes a policy of its own.
func tlsPolicies() []obj {
	return []obj{
		{"match": obj{p384OnlyName: obj{}}, "curves": []string{"secp384r1"}},
		{"curves": []string{"x25519mlkem768", "secp384r1", "x25519", "secp256r1"}},
	}
}

// p384Only matches clients that can do P-384 but not X25519MLKEM768.
type p384Only struct{}

func init() { caddy.RegisterModule(p384Only{}) }

func (p384Only) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{ID: "tls.handshake_match." + p384OnlyName, New: func() caddy.Module { return new(p384Only) }}
}

func (p384Only) Match(hello *tls.ClientHelloInfo) bool {
	return slices.Contains(hello.SupportedCurves, tls.CurveP384) &&
		!slices.Contains(hello.SupportedCurves, tls.X25519MLKEM768)
}

var _ caddytls.ConnectionMatcher = p384Only{}
