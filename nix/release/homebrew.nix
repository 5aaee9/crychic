{
  lib,
  writeShellApplication,
  coreutils,
  gh,
  gnugrep,
  gnused,
  jq,
  crychic-unwrapped,
  cask,
}:
let
  inherit (crychic-unwrapped) version versionInfo;
in
writeShellApplication {
  name = "homebrew-release";
  meta.platforms = lib.platforms.linux;
  runtimeInputs = [
    coreutils
    gh
    gnugrep
    gnused
    jq
  ];
  text = ''
    if [[ $# == 1 && $1 == --print-path ]]; then
      echo "$0"
      exit 0
    fi
    if [[ $# != 1 || $1 != publish ]]; then
      echo 'usage: homebrew-release publish' >&2
      exit 2
    fi
    if ${lib.boolToString versionInfo.development}; then
      echo 'Cannot publish a development build' >&2
      exit 1
    fi
    file=$(echo ${cask}/*.rb)
    name=$(basename "$file")
    url=repos/''${TAP:?Set TAP to OWNER/REPO}/contents/Casks/$name
    build_of() { sed -n 's/^  version "[^,]*,\(.*\)"$/\1/p' "$1"; }

    work=$(mktemp -d)
    trap 'rm -rf -- "$work"' EXIT
    args=(-f "message=''${name%.rb} ${version}" -f "content=$(base64 -w0 "$file")")
    if gh api "$url" >"$work/current.json" 2>"$work/error"; then
      jq -r .content "$work/current.json" | base64 -d >"$work/current.rb"
      if cmp -s "$file" "$work/current.rb"; then
        echo "$name is up to date"
        exit 0
      fi
      if ! printf '%s\n' "$(build_of "$work/current.rb")" "$(build_of "$file")" | sort -VC; then
        echo "Skipping $name: the tap has a newer build"
        exit 0
      fi
      # GitHub refuses the write if the file changed since it was read.
      args+=(-f "sha=$(jq -r .sha "$work/current.json")")
    elif ! grep -qF 'HTTP 404' "$work/error"; then
      cat "$work/error" >&2
      exit 1
    fi
    gh api -X PUT "$url" "''${args[@]}" --jq .commit.html_url
  '';
}
