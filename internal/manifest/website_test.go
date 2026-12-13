package manifest

import "testing"

// Parse the deployed config with the box evaluator as well as TypeScript.
// The operations worker needs its own lifetime and no public routes.
func TestWebsiteOperations(t *testing.T) {
	m, _, err := Load("../../site/tiffin.config.ts", nil)
	if err != nil {
		t.Fatal(err)
	}
	ops, ok := m.Apps["operations"]
	if !ok || ops.Role != RoleWorker || ops.Builder != BuilderDockerfile || len(ops.Routes) != 0 || ops.Git == nil || ops.Git.Path != "site" || ops.Git.Previews != PreviewsOff {
		t.Fatal("website operations must be a private worker built from site with previews off")
	}
}
