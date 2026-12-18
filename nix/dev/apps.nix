{
  tools,
  goModules,
  matrix-spec-main,
}:

rec {
  inherit (tools) nsgo;
  nilaway = tools.callPackage ./pkgs/nilaway/package.nix { inherit goModules; };
  vm = tools.callPackage ./vm/cli.nix { };
  matrix-drift = tools.callPackage ./pkgs/matrix-drift/package.nix { inherit matrix-spec-main; };

  update-nilaway = nilaway.updateScript;
  update-nsgo = tools.nsgo.updateScript;
  update-appimage-type2-runtime = tools.appimage-type2-runtime.updateScript;
  update-libdmg-hfsplus = tools.libdmg-hfsplus.updateScript;
}
