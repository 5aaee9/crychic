# shellcheck shell=bash

checkGlibcFloor() {
  local floor=GLIBC_@glibcFloor@ output file newest
  echo "checking that no ELF file needs a glibc newer than @glibcFloor@"
  for output in $(getAllOutputNames); do
    while IFS= read -r -d '' file; do
      isELF "$file" || continue
      newest=$(@objdump@ -T "$file" | grep -o 'GLIBC_2\.[0-9]*' | sort -uV | tail -n1 || true)
      if [[ -n $newest && $(printf '%s\n' "$newest" "$floor" | sort -V | tail -n1) != "$floor" ]]; then
        echo "$file needs $newest, newer than glibc @glibcFloor@" >&2
        exit 1
      fi
    done < <(find "${!output}" -type f -print0)
  done
}

postFixupHooks+=(checkGlibcFloor)
