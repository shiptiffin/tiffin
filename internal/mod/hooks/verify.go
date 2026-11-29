package hooks

// Signature checks, one per verifier a source names. Each takes the raw
// body, the request's headers and the source's secret, and gives the
// sender's event id (what the inbox dedupes on) or why it refused.

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/shiptiffin/tiffin/internal/manifest"
)

// tolerance is how far a signed timestamp may be from now (Stripe's and
// Standard Webhooks' libraries default to 5 minutes): an old signature
// replayed is refused.
const tolerance = 5 * time.Minute

var (
	errNoStripeSignature = errors.New("the Stripe-Signature header has no t= timestamp or v1= signature")
	errNoStandardHeaders = errors.New("the webhook-id, webhook-timestamp and webhook-signature headers are needed (Standard Webhooks)")
	errNoGitHubSignature = errors.New("the X-Hub-Signature-256 header (sha256=<hex>) is missing: set a secret on the GitHub webhook")
	errNoGitHubDelivery  = errors.New("the X-GitHub-Delivery header is missing")
	errBadSignature      = errors.New("no signature matches: wrong signing secret, or the body was changed")
	errStale             = errors.New("the signature's timestamp is more than 5 minutes from now (a replay?)")
	errBadSecret         = errors.New("the source's secret is not a Standard Webhooks secret (whsec_ and base64)")
	errNoEventID         = errors.New("the event has no id")
)

// verifier is how a source's requests are checked.
type verifier struct {
	Verify   string // manifest.Verify*
	Header   string // hmac: the signature's header
	Encoding string // hmac: hex or base64
	IDHeader string // hmac: the event id's header ("": a hash of the body)
}

// check verifies one request and returns the event's id.
func (v verifier) check(body []byte, h http.Header, secret string, now time.Time) (string, error) {
	switch v.Verify {
	case manifest.VerifyStripe:
		if err := verifyStripe(body, h.Get("Stripe-Signature"), secret, now); err != nil {
			return "", err
		}
		var ev struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(body, &ev) != nil || ev.ID == "" {
			return "", errNoEventID
		}
		return ev.ID, nil
	case manifest.VerifyStandard:
		id := h.Get("webhook-id")
		if err := verifyStandard(body, id, h.Get("webhook-timestamp"), h.Get("webhook-signature"), secret, now); err != nil {
			return "", err
		}
		return id, nil
	case manifest.VerifyGitHub:
		if err := verifyGitHub(body, h.Get("X-Hub-Signature-256"), secret); err != nil {
			return "", err
		}
		id := h.Get("X-GitHub-Delivery")
		if id == "" {
			return "", errNoGitHubDelivery
		}
		return id, nil
	case manifest.VerifyHMAC:
		if err := verifyHMAC(body, h.Get(v.Header), v.Encoding, secret); err != nil {
			return "", err
		}
		if v.IDHeader != "" {
			id := h.Get(v.IDHeader)
			if id == "" {
				return "", errors.New("the " + v.IDHeader + " header (the event id) is missing")
			}
			return id, nil
		}
		sum := sha256.Sum256(body)
		return "sha256:" + hex.EncodeToString(sum[:16]), nil
	}
	return "", errors.New("unknown verifier " + strconv.Quote(v.Verify))
}

// verifyStripe checks a Stripe-Signature header: t=<unix>,v1=<hex>[,v1=...]
// where v1 is HMAC-SHA256(secret, "<t>.<body>"). Any v1 may match (Stripe
// signs with each secret while a rolled one is still valid).
func verifyStripe(body []byte, header, secret string, now time.Time) error {
	var ts string
	var sigs []string
	for _, part := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch k {
		case "t":
			ts = v
		case "v1":
			sigs = append(sigs, v)
		}
	}
	t, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || len(sigs) == 0 {
		return errNoStripeSignature
	}
	want := []byte(hex.EncodeToString(sign([]byte(secret), []byte(ts), []byte{'.'}, body)))
	if !anyEqual(sigs, want) {
		return errBadSignature
	}
	return fresh(t, now)
}

// verifyStandard checks Standard Webhooks (standardwebhooks.com: Resend,
// Clerk, Svix and others): webhook-signature is space separated
// "v1,<base64>" entries, each HMAC-SHA256 of "<id>.<timestamp>.<body>" with
// the secret after whsec_, base64 decoded.
func verifyStandard(body []byte, id, ts, header, secret string, now time.Time) error {
	if id == "" || ts == "" || header == "" {
		return errNoStandardHeaders
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	if err != nil || len(key) == 0 {
		return errBadSecret
	}
	t, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return errNoStandardHeaders
	}
	var sigs []string
	for _, part := range strings.Fields(header) {
		if v, ok := strings.CutPrefix(part, "v1,"); ok {
			sigs = append(sigs, v)
		}
	}
	want := []byte(base64.StdEncoding.EncodeToString(sign(key, []byte(id), []byte{'.'}, []byte(ts), []byte{'.'}, body)))
	if !anyEqual(sigs, want) {
		return errBadSignature
	}
	return fresh(t, now)
}

// verifyGitHub checks X-Hub-Signature-256: sha256=<hex> of the body.
func verifyGitHub(body []byte, header, secret string) error {
	sig, ok := strings.CutPrefix(header, "sha256=")
	if !ok || sig == "" {
		return errNoGitHubSignature
	}
	if !hmac.Equal([]byte(strings.ToLower(sig)), []byte(hex.EncodeToString(sign([]byte(secret), body)))) {
		return errBadSignature
	}
	return nil
}

// verifyHMAC checks a plain HMAC-SHA256 of the body in a header, hex or
// base64, with or without a "sha256=" prefix.
func verifyHMAC(body []byte, header, encoding, secret string) error {
	sig := strings.TrimSpace(header)
	sig = strings.TrimPrefix(sig, "sha256=")
	if sig == "" {
		return errors.New("the signature header is missing")
	}
	mac := sign([]byte(secret), body)
	var want string
	if encoding == "base64" {
		want = base64.StdEncoding.EncodeToString(mac)
	} else {
		want, sig = hex.EncodeToString(mac), strings.ToLower(sig)
	}
	if !hmac.Equal([]byte(sig), []byte(want)) {
		return errBadSignature
	}
	return nil
}

func sign(key []byte, parts ...[]byte) []byte {
	mac := hmac.New(sha256.New, key)
	for _, p := range parts {
		mac.Write(p)
	}
	return mac.Sum(nil)
}

func anyEqual(sigs []string, want []byte) bool {
	match := false
	for _, s := range sigs {
		if hmac.Equal([]byte(s), want) {
			match = true
		}
	}
	return match
}

func fresh(unix int64, now time.Time) error {
	if d := now.Sub(time.Unix(unix, 0)); d > tolerance || d < -tolerance {
		return errStale
	}
	return nil
}
