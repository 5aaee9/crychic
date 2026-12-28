{
  lib,
  stdenv,
  fetchFromGitHub,
  cmake,
  zlib,
  bzip2,
  xz,
  openssl,
  lzfse,
  writeShellApplication,
  gh,
  jq,
  nix,
}:

stdenv.mkDerivation (finalAttrs: {
  pname = "libdmg-hfsplus";
  version = "0.5-unstable-${finalAttrs.passthru.source.date}";

  src = fetchFromGitHub {
    owner = "mozilla";
    repo = "libdmg-hfsplus";
    inherit (finalAttrs.passthru.source) rev hash;
  };

  passthru.source = lib.importJSON ./source.json;

  passthru.updateScript = writeShellApplication {
    name = "update-libdmg-hfsplus";
    runtimeInputs = [
      gh
      jq
      nix
    ];
    text = ''
      repo=mozilla/libdmg-hfsplus
      commit=$(gh api "repos/$repo/commits/HEAD")
      rev=$(jq -er '.sha | select(test("^[0-9a-f]{40}$"))' <<< "$commit")
      [[ $rev != "${finalAttrs.passthru.source.rev}" ]] || exit 0
      date=$(jq -er '.commit.committer.date[:10] | select(test("^[0-9]{4}-[0-9]{2}-[0-9]{2}$"))' <<< "$commit")
      hash=$(nix store prefetch-file --json --unpack "https://github.com/$repo/archive/$rev.tar.gz" | jq -er .hash)
      jq -n --arg date "$date" --arg rev "$rev" --arg hash "$hash" \
        '{date: $date, rev: $rev, hash: $hash}' > nix/pkgs/libdmg-hfsplus/source.json
    '';
  };

  nativeBuildInputs = [ cmake ];
  buildInputs = [
    zlib
    bzip2
    xz
    openssl
    lzfse
  ];

  meta = {
    description = "Tools that write HFS+ volumes and Apple disk images without macOS";
    homepage = "https://github.com/mozilla/libdmg-hfsplus";
    license = lib.licenses.gpl3Only;
    mainProgram = "dmg";
    platforms = lib.platforms.unix;
  };
})
