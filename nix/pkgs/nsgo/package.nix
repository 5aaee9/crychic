{
  lib,
  buildGoLatestModule,
  go_latest,
  goModules,
  androidRuntime ? null,
  writeShellApplication,
}:

buildGoLatestModule (finalAttrs: {
  name = if androidRuntime == null then "nsgo" else "nsgo-android";
  src = lib.fileset.toSource {
    root = ../../..;
    fileset = lib.fileset.unions [
      ../../../go.mod
      ../../../go.sum
    ];
  };
  vendorHash = null;
  postConfigure =
    if androidRuntime == null then
      ''
        ln -s ${goModules} vendor
      ''
    else
      ''
        cp -r --reflink=auto ${goModules} vendor
        runtimeDir="vendor/${finalAttrs.passthru.source.module}/internal/platform/android/runtime"
        chmod -R u+w "$runtimeDir"
        cp ${androidRuntime}/classes.dex ${androidRuntime}/classes.jar ${androidRuntime}/source.sha256 "$runtimeDir/"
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
