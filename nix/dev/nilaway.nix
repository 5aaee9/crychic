{
  stdenvNoCC,
  go_latest,
  crychic-unwrapped,
}:
stdenvNoCC.mkDerivation {
  name = "nilaway";
  nativeBuildInputs = [ go_latest ];
  buildCommand = ''
    mkdir src && cd src
    cp ${../../go.mod} go.mod
    cp ${../../go.sum} go.sum
    ln -s ${crychic-unwrapped.goModules} vendor
    HOME=$TMPDIR GOCACHE=$TMPDIR/go-cache CGO_ENABLED=0 \
      go build -mod=vendor -trimpath -o $out/bin/nilaway go.uber.org/nilaway/cmd/nilaway
  '';
  meta.mainProgram = "nilaway";
}
