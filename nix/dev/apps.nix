{
  tools,
  inputs,
}:

rec {
  inherit (tools) nsgo;
  nilaway = tools.callPackage ./pkgs/nilaway/package.nix {
    inherit (tools.crychic-unwrapped) goModules;
  };
  vm = tools.callPackage ./vm/cli.nix { };
  matrix-drift = tools.callPackage ./pkgs/matrix-drift/package.nix {
    inherit (inputs) matrix-spec-main;
  };

  update-nilaway = nilaway.updateScript;
  update-nsgo = tools.nsgo.updateScript;
  update-appimage-type2-runtime = tools.appimage-type2-runtime.updateScript;
  update-libdmg-hfsplus = tools.libdmg-hfsplus.updateScript;
}
