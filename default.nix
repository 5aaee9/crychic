{
  # The result of builtins.fetchGit also carries the commit the build is versioned by.
  # A forge's tarball carries it in .git_archival.json.
  src ?
    let
      archive = import ./nix/lib/archive-info.nix (
        builtins.fromJSON (builtins.readFile ./.git_archival.json)
      );
    in
    if archive == null then ./. else archive // { outPath = ./.; },
}:
(import (
  let
    lock = builtins.fromJSON (builtins.readFile ./nix/dev/flake.lock);
    nodeName = lock.nodes.root.inputs.flake-compat;
  in
  fetchTarball {
    url =
      lock.nodes.${nodeName}.locked.url
        or "https://github.com/NixOS/flake-compat/archive/${lock.nodes.${nodeName}.locked.rev}.tar.gz";
    sha256 = lock.nodes.${nodeName}.locked.narHash;
  }
) { inherit src; }).defaultNix
