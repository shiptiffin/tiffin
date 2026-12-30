package desk

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shiptiffin/tiffin/internal/edge"
)

// Every message carries a proof that a page did a little work for it: a
// number that makes SHA-256(pass + number) start with proofBits zero bits.
// The chat finds one in the background while the visitor types. A script that
// posts straight to the chat has none, so it gets no answer, costs nothing
// and can't have the owner emailed.
const (
	proofBits = 15 // some 33,000 hashes: well under a second in a browser
	proofTTL  = 10 * time.Minute
)

// proofs hands out passes and checks what comes back. It is all in memory: a
// pass from before a restart is refused, and the chat gets itself a new one.
type proofs struct {
	key  [32]byte
	bits int
	mu   sync.Mutex
	used map[string]time.Time // pass -> when it runs out
	now  func() time.Time
}

func (p *proofs) reset() {
	_, _ = rand.Read(p.key[:])
	p.bits, p.used, p.now = proofBits, map[string]time.Time{}, time.Now
}

func (p *proofs) sign(host, payload string) string {
	h := hmac.New(sha256.New, p.key[:])
	h.Write([]byte(strings.ToLower(host) + "\n" + payload))
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// pass is "<random>.<unix time>.<signature>", for one host.
func (p *proofs) pass(host string) string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	payload := hex.EncodeToString(b[:]) + "." + strconv.FormatInt(p.now().Unix(), 10)
	return payload + "." + p.sign(host, payload)
}

// ok reports whether proof, "<pass>:<number>", holds for host, once.
func (p *proofs) ok(host, proof string) bool {
	pass, n, found := strings.Cut(proof, ":")
	if !found || len(pass) > 120 || n == "" || len(n) > 20 {
		return false
	}
	f := strings.Split(pass, ".")
	if len(f) != 3 || !hmac.Equal([]byte(f[2]), []byte(p.sign(host, f[0]+"."+f[1]))) {
		return false
	}
	at, err := strconv.ParseInt(f[1], 10, 64)
	if err != nil || edge.LeadingZeroBits(pass, n) < p.bits {
		return false
	}
	now, end := p.now(), time.Unix(at, 0).Add(proofTTL)
	if !now.Before(end) {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, t := range p.used {
		if !now.Before(t) {
			delete(p.used, k)
		}
	}
	if _, twice := p.used[pass]; twice {
		return false
	}
	p.used[pass] = end
	return true
}

// visitorPass gives a page what its next message needs.
func (m *Module) visitorPass(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		reply(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET only"})
		return
	}
	reply(w, http.StatusOK, map[string]any{"pass": m.proofs.pass(r.Host), "bits": m.proofs.bits})
}
