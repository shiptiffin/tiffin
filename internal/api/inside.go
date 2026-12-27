package api

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"github.com/shiptiffin/tiffin/internal/tokens"
)

// Inside serves operations to the platform itself, which may read every
// project. It is never listened on: call its ServeHTTP.
func Inside(register func(huma.API)) http.Handler {
	mux := http.NewServeMux()
	cfg := huma.DefaultConfig("inside", "")
	cfg.Components.Schemas = huma.NewMapRegistry("#/components/schemas/", schemaNamer)
	cfg.OpenAPIPath, cfg.DocsPath, cfg.SchemasPath, cfg.CreateHooks = "", "", "", nil
	a := humago.New(mux, cfg)
	self := &tokens.Principal{Name: "tiffin", Kind: "platform", Scopes: []tokens.Scope{tokens.ScopeRead}, Projects: []string{"*"}}
	a.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) { next(huma.WithValue(ctx, ctxKey{}, self)) })
	register(a)
	return mux
}
