# shellcheck shell=bash
: "${GPG_PRIVATE_KEY:?}" "${GPG_PASSPHRASE:?}"
export -n GPG_PRIVATE_KEY GPG_PASSPHRASE
echo allow-preset-passphrase >gpg/gpg-agent.conf
gpg --batch --import <<<"$GPG_PRIVATE_KEY"
unset GPG_PRIVATE_KEY
gpg --with-colons --list-secret-keys >keys
key=$(awk -F: '$1 == "fpr" {print $10; exit}' keys)
test -n "$key"
while read -r grip; do
  printf %s "$GPG_PASSPHRASE" | gpg-preset-passphrase --preset "$grip"
done < <(awk -F: '$1 == "grp" {print $10}' keys)
unset GPG_PASSPHRASE
