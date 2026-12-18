# shellcheck shell=bash
: "${key:?}" "${work:?}"
(
  cd slackware || exit
  gpg --armor --export "$key" >GPG-KEY
  files=(./*.txz)
  file=${files[0]}
  txt=${file%.txz}.txt
  tar -xOf "$file" install/slack-desc >"$txt"
  tar -tvf "$file" >listing
  {
    echo "PACKAGE NAME:  ${file#./}"
    echo 'PACKAGE LOCATION:  .'
    echo "PACKAGE SIZE (compressed):  $(du -k --apparent-size "$file" | cut -f1) K"
    awk '{ size += $3 } END { printf "PACKAGE SIZE (uncompressed):  %d K\n", (size+1023)/1024 }' listing
    echo 'PACKAGE DESCRIPTION:'
    cat "$txt"
    echo
  } >PACKAGES.TXT
  gpg --batch -u "$key" --armor --detach-sign "$file"
  md5sum "$file" "$file.asc" "$txt" ./PACKAGES.TXT >CHECKSUMS.md5
  gpg --batch -u "$key" --armor --detach-sign CHECKSUMS.md5
  gpg --verify CHECKSUMS.md5.asc CHECKSUMS.md5
  md5sum -c CHECKSUMS.md5
)
if [[ -s xbps.pem ]]; then
  xbps_signer=$(openssl rsa -in xbps.pem -passin pass: -pubout -outform DER | sha256sum | cut -d' ' -f1)
  test -n "$xbps_signer"
  for cpu in x86_64 aarch64; do
    (
      cd xbps || exit
      export XBPS_ARCH=$cpu
      xbps-rindex -a ./*.$cpu.xbps
      xbps-rindex --privkey "$work/xbps.pem" --signedby Crychic -s .
      xbps-rindex --privkey "$work/xbps.pem" -S ./*.$cpu.xbps
      test -s "$cpu-repodata"
      xbps-query --repository="$PWD" -R -p pkgver crychic
    )
  done
  rm xbps.pem
else
  echo '::warning::XBPS_PRIVATE_KEY missing; skipping Void repository' >&2
fi
