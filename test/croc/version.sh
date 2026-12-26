#!/bin/sh
# Prints the croc version this repository installs, or sets it everywhere.
# Fails if the CROC= lines do not all have the same version.
#
#   test/croc/version.sh           # print it
#   test/croc/version.sh 1.2.3     # set it
set -eu
cd "$(dirname "$0")/../.."
FILES="README.md test/packages/check.sh test/packages/homebrew.sh"

if [ $# -gt 0 ]; then
    printf '%s\n' "$1" | grep -qxE '[0-9]+\.[0-9]+\.[0-9]+' || { echo "not a croc version: $1" >&2; exit 1; }
    for f in $FILES; do
        sed -i.bak "s/^CROC=.*/CROC=$1/" "$f"
        rm "$f.bak"
    done
fi

# shellcheck disable=SC2086 # FILES is a list
versions=$(sed -n 's/^CROC=//p' $FILES | sort -u)
if [ "$(printf '%s\n' "$versions" | wc -l)" -ne 1 ] || [ -z "$versions" ]; then
    echo "the croc versions differ:" >&2
    # shellcheck disable=SC2086
    grep -n '^CROC=' $FILES >&2
    exit 1
fi
echo "$versions"
