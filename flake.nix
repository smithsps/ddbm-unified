{
  description = "DDBM - Discord community bot: vanity tokens, a coin economy, and League match betting";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-25.11";
    flake-utils.url = "github:numtide/flake-utils";
  };

  outputs = { self, nixpkgs, flake-utils }:
    flake-utils.lib.eachDefaultSystem (system:
      let
        pkgs = import nixpkgs { inherit system; };
      in
      {
        # Both commands ship in one derivation: the importer is a cutover tool
        # that has to run against the same schema the service migrates to, so
        # building them apart invites a version skew nobody would notice.
        packages.default = pkgs.buildGoModule {
          pname = "ddbm";
          version = "0.1.0";
          src = ./.;
          vendorHash = "sha256-FDe0/uTjPP8Inr1MkBJ/u7jJcq9sDNimp1sSk89OzWo=";
          subPackages = [ "cmd/ddbm" "cmd/ddbm-import" ];

          # The SQLite driver is modernc's pure-Go port, so the binary is
          # static and can live in a scratch image.
          env.CGO_ENABLED = 0;
          ldflags = [ "-s" "-w" ];

          meta = {
            description = "DDBM Discord bot and admin server";
            mainProgram = "ddbm";
          };
        };

        packages.dockerImage =
          let
            ddbmPkg = self.packages.${system}.default;
          in
          pkgs.dockerTools.buildLayeredImage {
            name = "ddbm";
            tag = "latest";
            # curl is here only for the healthcheck; cacert is needed to reach
            # Discord and Riot over TLS.
            contents = [ ddbmPkg pkgs.cacert pkgs.curl ];
            fakeRootCommands = ''
              mkdir -p /data /tmp
              chmod 1777 /tmp
            '';
            enableFakechroot = true;
            config = {
              Cmd = [ "${ddbmPkg}/bin/ddbm" ];
              Env = [
                "HTTP_ADDR=:8080"
                "DATABASE_PATH=/data/ddbm.db"
                "SSL_CERT_FILE=${pkgs.cacert}/etc/ssl/certs/ca-bundle.crt"
              ];
              Labels = {
                "org.opencontainers.image.revision" = self.rev or self.dirtyRev or "unknown";
              };
              Healthcheck = {
                # Interval/Timeout/StartPeriod are Go time.Duration fields, so
                # the image config needs nanoseconds, not duration strings.
                Test = [ "CMD" "curl" "-fsS" "http://localhost:8080/healthz" ];
                Interval = 30 * 1000000000;
                Timeout = 5 * 1000000000;
                StartPeriod = 30 * 1000000000;
                Retries = 5;
              };
            };
          };

        devShells.default = pkgs.mkShell {
          packages = [ pkgs.go pkgs.gopls pkgs.gotools pkgs.sqlite ];
        };
      }
    );
}
