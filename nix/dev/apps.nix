{
  pkgs,
  inputs,
}:

rec {
  inherit (pkgs) nsgo;
  nilaway = pkgs.callPackage ./pkgs/nilaway/package.nix {
    inherit (pkgs.crychic-unwrapped) goModules;
  };
  vm = pkgs.callPackage ./vm/cli.nix { };
  matrix-drift = pkgs.callPackage ./pkgs/matrix-drift/package.nix {
    inherit (inputs) matrix-spec-main;
  };

  update-nilaway = nilaway.updateScript;
  update-nsgo = pkgs.nsgo.updateScript;
  update-appimage-type2-runtime = pkgs.appimage-type2-runtime.updateScript;
  update-libdmg-hfsplus = pkgs.libdmg-hfsplus.updateScript;
  update-crychic-tinyasr = pkgs.crychic-tinyasr.src.updateScript;
  update-crychic-ios-downloads = (pkgs.callPackage ../dist/ios/ipa.nix { }).downloads.updateScript;
}
