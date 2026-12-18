{
  lib,
  buildGoLatestModule,
  go_latest,
  goModules,
  writeShellApplication,
}:

buildGoLatestModule (finalAttrs: {
  name = "nilaway";
  src = lib.fileset.toSource {
    root = ../../../..;
    fileset = lib.fileset.unions [
      ../../../../go.mod
      ../../../../go.sum
    ];
  };
  vendorHash = null;
  postConfigure = ''
    ln -s ${goModules} vendor
  '';
  subPackages = [ "vendor/${finalAttrs.passthru.source.module}/cmd/nilaway" ];
  env.CGO_ENABLED = "0";
  doCheck = false;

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
