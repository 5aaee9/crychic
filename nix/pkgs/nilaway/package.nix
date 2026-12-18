{
  stdenvNoCC,
  go_latest,
  goModules,
  writeShellApplication,
}:

stdenvNoCC.mkDerivation (finalAttrs: {
  name = "nilaway";
  nativeBuildInputs = [ go_latest ];
  buildCommand = ''
    mkdir src && cd src
    cp ${../../../go.mod} go.mod
    cp ${../../../go.sum} go.sum
    ln -s ${goModules} vendor
    HOME=$TMPDIR GOCACHE=$TMPDIR/go-cache CGO_ENABLED=0 \
      go build -mod=vendor -trimpath -o $out/bin/nilaway ${finalAttrs.passthru.source.module}/cmd/nilaway
  '';

  passthru.source = {
    module = "go.uber.org/nilaway";
  };
  passthru.updateScript = writeShellApplication {
    name = "update-nilaway";
    runtimeInputs = [ go_latest ];
    text = ''
      go get -u ${finalAttrs.passthru.source.module}/cmd/nilaway
    '';
  };
  meta.mainProgram = "nilaway";
})
