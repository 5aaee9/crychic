# The commit that `git archive` wrote into .git_archival.json, with the attributes of
# builtins.fetchGit, or null in a checkout, which still has the placeholders.
{ rev, lastModified }:
let
  inherit (builtins) fromJSON match substring;

  seconds = fromJSON lastModified;
  mod = x: y: x - x / y * y;
  pad = n: if n < 10 then "0${toString n}" else toString n;

  # Days to a Gregorian date: https://howardhinnant.github.io/date_algorithms.html#civil_from_days
  # Years start in March, so the leap day comes last.
  days = seconds / 86400 + 719468;
  era = days / 146097;
  dayOfEra = mod days 146097;
  yearOfEra = (dayOfEra - dayOfEra / 1460 + dayOfEra / 36524 - dayOfEra / 146096) / 365;
  dayOfYear = dayOfEra - (365 * yearOfEra + yearOfEra / 4 - yearOfEra / 100);
  marchMonth = (5 * dayOfYear + 2) / 153;
  day = dayOfYear - (153 * marchMonth + 2) / 5 + 1;
  month = if marchMonth < 10 then marchMonth + 3 else marchMonth - 9;
  year = yearOfEra + era * 400 + (if month <= 2 then 1 else 0);
in
if match "[0-9a-f]{40}" rev == null then
  null
else
  {
    inherit rev;
    shortRev = substring 0 7 rev;
    lastModified = seconds;
    lastModifiedDate =
      toString year
      + pad month
      + pad day
      + pad (mod seconds 86400 / 3600)
      + pad (mod seconds 3600 / 60)
      + pad (mod seconds 60);
  }
