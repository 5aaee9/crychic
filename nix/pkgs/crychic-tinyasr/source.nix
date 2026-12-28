{
  lib,
  fetchFromGitHub,
  writeShellApplication,
  gh,
  jq,
  nix-prefetch-git,
}:

let
  source = lib.importJSON ./source.json;
  owner = "dkaraush";
  repo = "tinyasr";
  # The repository stores ~1.27 GiB of model weights under models/; fetch only
  # the Rust engine sources, C headers, and license.
  sparseCheckout = [
    "Cargo.toml"
    "LICENSE"
    "include"
    "src"
  ];
in
fetchFromGitHub {
  inherit owner repo sparseCheckout;
  inherit (source) rev hash;

  passthru = {
    inherit (source) date;
    updateScript = writeShellApplication {
      name = "update-crychic-tinyasr";
      runtimeInputs = [
        gh
        jq
        nix-prefetch-git
      ];
      text = ''
        commit=$(gh api "repos/${owner}/${repo}/commits/HEAD")
        rev=$(jq -er '.sha | select(test("^[0-9a-f]{40}$"))' <<< "$commit")
        [[ $rev != "${source.rev}" ]] || exit 0
        date=$(jq -er '.commit.committer.date[:10] | select(test("^[0-9]{4}-[0-9]{2}-[0-9]{2}$"))' <<< "$commit")
        hash=$(nix-prefetch-git --quiet --url "https://github.com/${owner}/${repo}.git" --rev "$rev" \
          --sparse-checkout ${lib.escapeShellArg (lib.concatLines sparseCheckout)} | jq -er .hash)
        jq -n --arg date "$date" --arg rev "$rev" --arg hash "$hash" \
          '{date: $date, rev: $rev, hash: $hash}' > nix/pkgs/crychic-tinyasr/source.json
      '';
    };
  };
}
