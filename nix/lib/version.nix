{
  version,
  lastModifiedDate ? null,
  shortRev ? null,
}:
let
  inherit (builtins)
    concatStringsSep
    elemAt
    fromJSON
    match
    ;

  semver = match "((0|[1-9][0-9]*)[.](0|[1-9][0-9]*)[.](0|[1-9][0-9]*))(-beta[.]([1-9][0-9]*))?" version;
  isCanary = version == "canary";
  # A dirty tree or a source without Git metadata cannot name the commit it was built from.
  # flake-compat dates a source without a commit time to the epoch.
  official = shortRev != null && lastModifiedDate != null && lastModifiedDate != "19700101000000";
  date = match "([0-9]{4})([0-9]{2})([0-9]{2})([0-9]{2})([0-9]{2})([0-9]{2})" lastModifiedDate;
  d = elemAt date;
  number = digits: fromJSON (elemAt (match "0*([0-9]+)" digits) 0);
  join = sep: numbers: concatStringsSep sep (map toString numbers);

  # The commit time orders every channel's builds: YYYY.MMDD.HHMMSS.
  buildNumber =
    if official then
      join "." [
        (number (d 0))
        (number (d 1 + d 2))
        (number (d 3 + d 4 + d 5))
      ]
    else
      "0";
  # Android's versionCode, an integer up to 2100000000: the commit time in seconds since 2026.
  versionCode =
    let
      month = number (d 1);
      # Years start in March, so a leap day ends one.
      year = number (d 0) - (if month > 2 then 0 else 1);
      days =
        365 * year + year / 4 - year / 100
        + year / 400
        + (153 * (month + (if month > 2 then -3 else 9)) + 2) / 5
        + number (d 2);
      # The same sum for 2026-01-01.
      epoch = 739923;
    in
    if official then
      ((days - epoch) * 24 + number (d 3)) * 3600 + number (d 4) * 60 + number (d 5)
    else
      1;
  stamp = "${d 0}${d 1}${d 2}.${d 3}${d 4}${d 5}";
  baseVersion = elemAt semver 0;
  beta = elemAt semver 5;
in
if !isCanary && semver == null then
  throw "VERSION must be canary, X.Y.Z or X.Y.Z-beta.N, got ${version}"
else if official && date == null then
  throw "Invalid lastModifiedDate: ${lastModifiedDate}"
else
  {
    inherit buildNumber versionCode;
    development = !official;
    channel =
      if isCanary then
        "canary"
      else if beta != null then
        "beta"
      else
        "";
    version =
      if !isCanary then
        version
      else if official then
        "canary-${stamp}-${shortRev}"
      else
        "canary-dev";
    # ISO date for AppStream release metadata.
    releaseDate = if official then "${d 0}-${d 1}-${d 2}" else "1970-01-01";
    # CFBundleShortVersionString takes three integers.
    shortVersion =
      if !isCanary then
        baseVersion
      else if official then
        buildNumber
      else
        "0.0.0";
    # FILEVERSION takes four 16-bit parts, so HHMMSS splits in two.
    windowsVersion =
      if official then
        join "," [
          (number (d 0))
          (number (d 1 + d 2))
          (number (d 3 + d 4))
          (number (d 5))
        ]
      else
        "0,0,0,0";
    # dpkg must order packages as the updater orders builds.
    debianVersion =
      buildNumber
      + "+"
      + (
        if isCanary then
          (if official then "canary.${shortRev}" else "canary.dev")
        else if beta != null then
          "${baseVersion}~beta.${beta}"
        else
          baseVersion
      );
    # pacman, xbps, and Slackware must order packages as the updater orders builds.
    archVersion =
      buildNumber
      + "."
      + (
        if isCanary then
          (if official then "canary.${shortRev}" else "canary.dev")
        else if beta != null then
          "${baseVersion}beta${beta}"
        else
          baseVersion
      );
    # Scoop compares version segments left to right, so lead with buildNumber.
    scoopVersion =
      buildNumber
      + "-"
      + (if isCanary then (if official then "canary.${shortRev}" else "canary.dev") else version);
  }
