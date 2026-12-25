package desk

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png"
	"net/http"

	"github.com/shiptiffin/tiffin/internal/api"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// The face of the chat: a drawn man (the default) or woman, the owner's own
// picture, or none.
const (
	faceMan   = "man"
	faceWoman = "woman"
	faceOwn   = "own"
	faceNone  = "none"

	facePath  = basePath + "/face/"
	faceSize  = 192 // px a side: sharp at twice the largest size it shows at
	maxPixels = 40 << 20
)

var (
	//go:embed man.webp
	manWebP []byte
	//go:embed woman.webp
	womanWebP []byte
)

func pictureKey(project string) string { return "picture/" + project }

func fingerprint(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:6])
}

// squared makes any picture a small square JPEG: its middle, without what a
// camera writes into the file (where it was taken, say).
func squared(b []byte) ([]byte, error) {
	bad := func(why string) error {
		pb := api.NewProblem(422, "validation", "picture: "+why)
		pb.Hint = "use a PNG, JPEG or WebP image"
		return pb
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, bad("this file isn't a picture that can be read")
	}
	if cfg.Width < 64 || cfg.Height < 64 {
		return nil, bad("it must be at least 64 pixels wide and high")
	}
	if cfg.Width*cfg.Height > maxPixels {
		return nil, bad("it has too many pixels")
	}
	src, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, bad("this file isn't a picture that can be read")
	}
	r := src.Bounds()
	side := min(r.Dx(), r.Dy())
	// Heads are in the upper half of a tall picture.
	x, y := r.Min.X+(r.Dx()-side)/2, r.Min.Y+(r.Dy()-side)/4
	dst := image.NewRGBA(image.Rect(0, 0, faceSize, faceSize))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, image.Rect(x, y, x+side, y+side), draw.Over, nil)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 88}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func (m *Module) picture(ctx context.Context, project string) ([]byte, error) {
	b, _, err := m.p.DB.KVGet(ctx, kvNS, pictureKey(project))
	return b, err
}

// faceURL is where a page gets the face; its version changes with the picture.
func (s Settings) faceURL() string {
	switch s.Avatar {
	case faceNone:
		return ""
	case faceWoman:
		return facePath + "woman?v=" + fingerprint(womanWebP)
	case faceOwn:
		if s.Picture != "" {
			return facePath + "own?v=" + s.Picture
		}
	}
	return facePath + "man?v=" + fingerprint(manWebP)
}

func (m *Module) face(w http.ResponseWriter, r *http.Request) {
	var b []byte
	kind := "image/webp"
	switch r.URL.Path[len(facePath):] {
	case faceMan:
		b = manWebP
	case faceWoman:
		b = womanWebP
	case faceOwn:
		if site, ok := m.sites.Lookup(r.Context(), r.Host, "/"); ok {
			if s, err := m.settings(r.Context(), site.Project); err == nil && s.Enabled && s.Avatar == faceOwn {
				b, _ = m.picture(r.Context(), site.Project)
				kind = "image/jpeg"
			}
		}
	}
	if len(b) == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	_, _ = w.Write(b)
}
