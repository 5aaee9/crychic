{
  stdenvNoCC,
  go_latest,
  goModules,
  writeShellApplication,
}:

stdenvNoCC.mkDerivation (finalAttrs: {
  name = "nsgo";
  nativeBuildInputs = [ go_latest ];
  buildCommand = ''
    mkdir src && cd src
    cp ${../../../go.mod} go.mod
    cp ${../../../go.sum} go.sum
    ln -s ${goModules} vendor
    HOME=$TMPDIR GOCACHE=$TMPDIR/go-cache CGO_ENABLED=0 \
      go build -mod=vendor -trimpath -o $out/bin/nsgo ${finalAttrs.passthru.source.module}/cmd/nsgo
  '';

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
