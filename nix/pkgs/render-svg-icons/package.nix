{
  lib,
  runCommand,
  librsvg,
}:

# Renders an SVG into square PNGs, one $out/<size>.png for each size.
{
  name,
  svg,
  sizes,
}:
runCommand name { nativeBuildInputs = [ librsvg ]; } ''
  mkdir $out
  for size in ${lib.concatMapStringsSep " " toString sizes}; do
    rsvg-convert -w $size -h $size ${svg} -o $out/$size.png
  done
''
