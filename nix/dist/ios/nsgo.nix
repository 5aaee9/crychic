{
  crychic-unwrapped,
  fetchpatch2,
}:

# The pinned nsgo packages for iOS on a Mac alone, and downloads libraries while
# it does. Only this package takes the changes below; drop them, and use
# crychic-unwrapped.nsgo, once the pinned nsgo has both.
crychic-unwrapped.nsgo.overrideAttrs (
  old:
  let
    source = "vendor/${old.passthru.source.module}";
    # Go vendoring omits them.
    excludes = [
      "changelog.d/*"
      "docs/*"
      "skills/*"
      "*_test.go"
    ];
    changes = [
      (fetchpatch2 {
        name = "nsgo-ios-on-linux.patch"; # crychic-dev/nsgo#16
        url = "https://github.com/crychic-dev/nsgo/compare/d10a60166d9802c2080bf8d99068375bd2cbe5da...1227fdc138fd73c90f91525a4f5777671a4455bf.diff";
        inherit excludes;
        hash = "sha256-j/lmpwh+ZGYuIV//6eza6uyktb5dO4fSt8xyKOgSuIs=";
      })
      (fetchpatch2 {
        name = "nsgo-offline-packaging.patch"; # crychic-dev/nsgo#17
        url = "https://github.com/crychic-dev/nsgo/compare/d10a60166d9802c2080bf8d99068375bd2cbe5da...f243c0999fc3d410d46e324f1a5fbe425e678875.diff";
        inherit excludes;
        hash = "sha256-0qW9ocS+PuytFWq1jwfLBbgYLDoUOTBs5AwNG+7rBkQ=";
      })
    ];
  in
  {
    name = "nsgo-ios";
    postConfigure = ''
      cp -r --reflink=auto ${crychic-unwrapped.goModules} vendor
      chmod -R u+w ${source}/cmd/nsgo
      cat ${toString changes} | patch -d ${source} -p1
    '';
  }
)
