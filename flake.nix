{
  description = "WowRouter — local-first OpenAI-compatible AI router (Go server; panel built with npm)";

  inputs = {
    # apps/server/go.mod requires Go 1.26.12, so this needs a nixpkgs
    # revision whose `go` is at least that new. nixos-unstable is the
    # safe default; pin it with `nix flake update` (which also writes
    # flake.lock — not committed yet because this flake was authored
    # on a machine without Nix, see the vendorHash note below).
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
  };

  outputs =
    { self, nixpkgs }:
    let
      systems = [
        "x86_64-linux"
        "aarch64-linux"
        "x86_64-darwin"
        "aarch64-darwin"
      ];
      forAllSystems = nixpkgs.lib.genAttrs systems;
      # The release version lives in the root package.json (see README).
      version = (builtins.fromJSON (builtins.readFile ./package.json)).version;
    in
    {
      packages = forAllSystems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        {
          # The Go server only (apps/server, module airoute/server,
          # binary cmd/wowrouter) — the same binary the Dockerfile
          # builds with CGO disabled.
          #
          # The panel is NOT built here. It is an npm-workspaces Vite
          # app (apps/panel + packages/sse); building it in Nix needs
          # buildNpmPackage with an npmDepsHash for package-lock.json,
          # which cannot be produced or checked without Nix/network
          # access to the npm registry, so this flake does not pretend
          # to. Build the panel once with npm and point the server at
          # it (the server also auto-detects ./apps/panel/dist and a
          # `panel` folder next to the binary):
          #
          #   npm ci && npm run build:panel
          #   nix run . -- -web apps/panel/dist
          #
          # The Docker image (Dockerfile) remains the one-command way
          # to get server + panel together; see docs/docker.md.
          default = pkgs.buildGoModule {
            pname = "wowrouter";
            inherit version;
            src = ./apps/server;
            subPackages = [ "cmd/wowrouter" ];

            # Hash of the `go mod vendor` tree for apps/server/go.mod,
            # computed from that output. If `nix build` reports a
            # mismatch (for example after go.mod/go.sum change, or if
            # nixpkgs' vendor step normalises the tree differently),
            # replace this with the hash Nix prints — that is the
            # normal update path for this value.
            vendorHash = "sha256-cfr7qTIMLdG3CSkdFkESpG9wmC437Qw5e9uK2ILPbG0=";

            env.CGO_ENABLED = "0";
            ldflags = [
              "-s"
              "-w"
            ];

            # The full Go suite runs in CI (`go test -race
            # ./apps/server/...`); keep `nix build` to building.
            doCheck = false;

            meta = {
              description = "Local-first OpenAI-compatible AI router (server binary; build the panel with npm, see flake comments)";
              homepage = "https://github.com/foisalislambd/wowrouter";
              license = pkgs.lib.licenses.mit;
              mainProgram = "wowrouter";
            };
          };
        }
      );

      apps = forAllSystems (system: {
        default = {
          type = "app";
          program = "${self.packages.${system}.default}/bin/wowrouter";
        };
      });

      devShells = forAllSystems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        {
          # Matches the repo's requirements: Go 1.26+ for the server
          # and Node 22 (engines say >=20; the Dockerfile uses
          # node:22) for the panel. `npm` ships with nodejs.
          default = pkgs.mkShell {
            packages = [
              pkgs.go
              pkgs.nodejs_22
            ];
          };
        }
      );
    };
}
