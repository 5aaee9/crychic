{
  lib,
  runCommand,
  dpkg,
  pacman,
  xbps,
}:
let
  parse =
    version: lastModifiedDate:
    import ../../lib/version.nix {
      inherit version lastModifiedDate;
      shortRev = "3fb3e75";
    };
  # Channels interleave: only the commit time orders builds.
  ordered = [
    (parse "0.2.0" "20261231235959")
    (parse "canary" "20270101000000")
    (parse "0.3.0-beta.1" "20270105093005")
    (parse "canary" "20270105093006")
    (parse "0.2.1" "20270210000000")
    (parse "0.3.0" "20271218143005")
  ];
  invalid = [
    "0.1.0-canary.1"
    "v0.1.0"
    "0.1"
    "01.0.0"
    "0.1.0-beta.0"
    "0.1.0-rc.1"
    "Canary"
    ""
  ];
  # CFBundleVersion and CFBundleShortVersionString: one to three integers, which macOS compares.
  appleVersion = v: builtins.match "[0-9]+([.][0-9]+){0,2}" v != null;
  windowsParts = v: map lib.toInt (lib.splitString "," v.windowsVersion);
  checkXbpsLess = a: b: ''
    set +e
    xbps-uhelper cmpver "crychic-${a}_1" "crychic-${b}_1"
    rc=$?
    set -e
    test "$rc" -eq 255
  '';
  compare =
    a: b:
    assert builtins.compareVersions a.buildNumber b.buildNumber < 0;
    assert builtins.compareVersions a.scoopVersion b.scoopVersion < 0;
    assert a.versionCode < b.versionCode;
    assert lib.versionOlder (lib.replaceStrings [ "," ] [ "." ] a.windowsVersion) (
      lib.replaceStrings [ "," ] [ "." ] b.windowsVersion
    );
    ''
      dpkg --compare-versions ${a.debianVersion} lt ${b.debianVersion}
      test "$(vercmp ${a.archVersion}-1 ${b.archVersion}-1)" = -1
    ''
    + checkXbpsLess a.archVersion b.archVersion;
  canary = lib.elemAt ordered 1;
  beta = lib.elemAt ordered 2;
  dirty = import ../../lib/version.nix { version = "0.3.0"; };
  archiveInfo = import ../../lib/archive-info.nix;
  archiveDate =
    lastModified:
    (archiveInfo {
      rev = "3fb3e75000000000000000000000000000000000";
      inherit lastModified;
    }).lastModifiedDate;
in
assert lib.all (v: !(builtins.tryEval (parse v "20270101000000")).success) invalid;
assert canary.version == "canary-20270101.000000-3fb3e75" && canary.buildNumber == "2027.101.0";
assert canary.releaseDate == "2027-01-01";
assert beta.buildNumber == "2027.105.93005" && beta.windowsVersion == "2027,105,930,5";
assert canary.versionCode == 31536000 && dirty.versionCode == 1;
assert
  (parse "canary" "20280301000000").versionCode - (parse "canary" "20280228000000").versionCode
  == 2 * 86400;
assert beta.channel == "beta" && beta.shortVersion == "0.3.0";
assert lib.all (v: lib.all (n: n <= 65535) (windowsParts v)) ordered;
assert lib.all (v: appleVersion v.buildNumber && appleVersion v.shortVersion) (
  ordered ++ [ dirty ]
);
assert
  dirty.development
  && dirty.buildNumber == "0"
  && dirty.releaseDate == "1970-01-01"
  && !(lib.last ordered).development;
assert (parse "canary" "19700101000000").version == "canary-dev";
assert archiveDate "1709251199" == "20240229235959";
assert archiveDate "1798761600" == "20270101000000";
assert
  archiveInfo {
    rev = "$Format:%H$";
    lastModified = "$Format:%ct$";
  } == null;
runCommand "crychic-version-check"
  {
    nativeBuildInputs = [
      dpkg
      pacman
      xbps
    ];
  }
  (
    lib.concatMapStrings (v: "dpkg --validate-version ${v.debianVersion}\n") (ordered ++ [ dirty ])
    # Existing Arch and Void installs (0.x.y, 0.x.ybetaN, 0.r...) upgrade cleanly to buildNumber-prefixed versions.
    +
      lib.concatMapStrings
        (
          legacy:
          ''
            test "$(vercmp ${legacy}-1 ${(builtins.head ordered).archVersion}-1)" = -1
          ''
          + checkXbpsLess legacy (builtins.head ordered).archVersion
        )
        [
          "0.2.0"
          "0.2.0beta1"
          "0.r20261224140000.g3fb3e75"
        ]
    + lib.concatStrings (lib.zipListsWith compare ordered (builtins.tail ordered))
    + "touch $out"
  )
