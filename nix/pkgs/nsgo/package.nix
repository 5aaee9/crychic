{
  lib,
  buildGoLatestModule,
  go_latest,
  goModules,
  writeShellApplication,
}:

buildGoLatestModule (finalAttrs: {
  name = "nsgo";
  src = lib.fileset.toSource {
    root = ../../..;
    fileset = lib.fileset.unions [
      ../../../go.mod
      ../../../go.sum
    ];
  };
  vendorHash = null;
  postConfigure = ''
    ln -s ${goModules} vendor
  '';
  subPackages = [ "vendor/${finalAttrs.passthru.source.module}/cmd/nsgo" ];
  env.CGO_ENABLED = "0";
  doCheck = false;

  passthru.source = {
    module = "github.com/nsgo-dev/nsgo";
    fork = "github.com/crychic-dev/nsgo";
  };
  passthru.updateScript = writeShellApplication {
    name = "update-nsgo";
    runtimeInputs = [ go_latest ];
    text = ''
      fork=${finalAttrs.passthru.source.fork}
      version=$(go list -m -f '{{.Version}}' "$fork@crychic")
      go mod edit -replace="${finalAttrs.passthru.source.module}=$fork@$version"
    '';
  };
  meta.mainProgram = "nsgo";
})
