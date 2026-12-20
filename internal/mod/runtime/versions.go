package runtime

// Pinned upstream releases, in one place. Every download is verified against
// these sha256 sums before it is unpacked. To upgrade: change the version,
// update both sums from the release's own checksum file, run the e2e test.
//
//	nerdctl-full 2.4.4 bundles containerd 2.4.3, runc 1.6.0, BuildKit 0.35.2,
//	CNI plugins and tini (all Apache-2.0, tini MIT).
//	Railpack 0.40.1 (MIT) plans builds; its BuildKit frontend image runs them.
//	Bun 1.4.2 (MIT) builds static sites; Railpack installs Bun inside app images.
//	Node.js 24 is the major Railpack installs in app images. Railpack's own
//	default is "lts", which moves to a new major without a Tiffin release.
//	The exact release is pinned: the build cache keys on it, so a bare "24"
//	keeps the first 24.x a box built with and rebuilds miss Node's security
//	fixes. Renovate bumps it within 24.x.
const (
	NerdctlVersion  = "2.4.4"
	RailpackVersion = "0.40.1"
	BunVersion      = "1.4.5"
	NodeVersion     = "24.24.0"
)

// nerdctlFullSHA256 is per GOARCH (nerdctl-full-<v>-linux-<arch>.tar.gz).
var nerdctlFullSHA256 = map[string]string{
	"amd64": "736d77feb4f615641dfcc0f4d2a3c6a7aa015012e392a0771f18d1e68cf63772",
	"arm64": "b53b1552a91b9b7df83fd94be1650dacc92dcead8b415819a051c34bf39ef890",
}

// railpackSHA256 is per GOARCH (railpack-v<v>-<arch>-unknown-linux-musl.tar.gz).
var railpackSHA256 = map[string]string{
	"amd64": "2842de93e68713af9037e0bc0a398d7da78f3b96aa4804303a638db2bc69bd30",
	"arm64": "c24a064b586b8f4f8c2fab44dd5ef19253e4c6cc4e1df793b3ae19cd87f7a5d4",
}

// Images pulled by builds. Pinned by digest (multi-arch index).
const (
	// RailpackFrontend is the BuildKit frontend matching RailpackVersion.
	RailpackFrontend = "ghcr.io/railwayapp/railpack-frontend:v" + RailpackVersion + "@sha256:f1973377693af30c9b37a92c97c661c07b277ccdc6be909213c74c771f8d2d6d"
	// BunImage runs `bun install && bun run build` for static sites.
	BunImage = "docker.io/oven/bun:" + BunVersion + "-slim@sha256:b780593f3e10918cbdaec3d5a08d52224b9198069a65eb47812085c2ec007643"
)

// WorkflowPostgresWorld is the Workflow DevKit's Postgres world (Apache-2.0)
// the box adds to apps that use the DevKit, by the major version of the
// app's `workflow` package, which it must match.
var WorkflowPostgresWorld = map[string]string{"4": "4.3.9", "5": "5.0.1"}

func nerdctlURL(arch string) string {
	return "https://github.com/containerd/nerdctl/releases/download/v" + NerdctlVersion +
		"/nerdctl-full-" + NerdctlVersion + "-linux-" + arch + ".tar.gz"
}

func railpackURL(arch string) string {
	a := map[string]string{"amd64": "x86_64", "arm64": "arm64"}[arch]
	return "https://github.com/railwayapp/railpack/releases/download/v" + RailpackVersion +
		"/railpack-v" + RailpackVersion + "-" + a + "-unknown-linux-musl.tar.gz"
}
