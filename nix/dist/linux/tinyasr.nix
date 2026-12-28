{ lib, crychic-tinyasr-portable }:

# Shell lines that put portable libtinyasr.so beside crychic in Linux packages.
{
  install =
    { dir, licenses }:
    ''
      install -Dm755 "${lib.getLib crychic-tinyasr-portable}/lib/libtinyasr.so" "${dir}/libtinyasr.so"
      mkdir -p "${licenses}"
      cp -r --no-preserve=mode ${crychic-tinyasr-portable.out}/share/licenses/crychic-tinyasr/. "${licenses}/"
    '';
}
