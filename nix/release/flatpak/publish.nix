{
  lib,
  writeShellApplication,
  coreutils,
  flatpak,
  librsvg,
  gnupg,
  ostree,
  util-linux,
  gnugrep,
}:
writeShellApplication {
  name = "publish-flatpak";
  meta.platforms = lib.platforms.linux;
  runtimeEnv.GDK_PIXBUF_MODULE_FILE = "${librsvg}/lib/gdk-pixbuf-2.0/2.10.0/loaders.cache";
  runtimeInputs = [
    coreutils
    flatpak
    gnupg
    ostree
    util-linux
    gnugrep
  ];
  text = ''
    if [[ $# != 5 || ! $2 =~ ^(stable|beta|canary)$ ]]; then
      echo 'usage: publish-flatpak REPO BRANCH KEY_ID X86_64_TREE AARCH64_TREE' >&2
      exit 2
    fi
    : "''${GNUPGHOME:?Set GNUPGHOME to the signing key directory}"
    repo=$(realpath -m -- "$1")
    branch=$2
    exec 9>>"$repo.lock"
    flock -n 9 || { echo "Repository busy: $repo" >&2; exit 1; }
    if [[ -e $repo ]] && ! ostree refs --repo="$repo" >/dev/null; then
      echo "Not an OSTree repository: $repo" >&2
      exit 1
    fi
    sign=(--gpg-sign="$3" --gpg-homedir="$GNUPGHOME")
    shift 3
    work=$(mktemp -d -- "$repo.tmp.XXXXXXXX")
    stage=$work/repo
    trap 'rm -rf -- "$work"' EXIT

    # Finish both writable copies before touching the repository.
    for arch in x86_64 aarch64; do
      grep -Eq "^runtime=org[.]gnome[.]Platform/$arch/[0-9]+$" "$1/metadata" || {
        echo "Expected $arch Flatpak tree: $1" >&2
        exit 1
      }
      tree=$work/$arch
      cp -R -- "$1/." "$tree"
      shift
      chmod -R u+w "$tree"
      flatpak build-finish "$tree"
    done
    # Keep both refs and their signed summary together, even on export failure.
    if [[ -d $repo ]]; then cp -a --reflink=auto -- "$repo" "$stage"; fi
    for arch in x86_64 aarch64; do
      flatpak build-export --disable-sandbox --arch="$arch" --no-update-summary "''${sign[@]}" "$stage" "$work/$arch" "$branch"
    done
    flatpak build-update-repo --prune --prune-depth=2 --default-branch=stable "''${sign[@]}" "$stage"
    ostree fsck --repo="$stage"
    if [[ -d $repo ]]; then
      mv -T --exchange --no-copy -- "$stage" "$repo"
    else
      mv -T --no-copy -- "$stage" "$repo"
    fi
  '';
}
