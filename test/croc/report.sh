#!/bin/sh
# Keeps one GitHub issue open while croc-login pins an older croc than the
# latest release, and closes it once the pin is current. Run by
# .github/workflows/croc.yml, with GH_TOKEN, GH_REPO and RUN_URL set.
#
#   test/croc/report.sh <pinned version> <latest version> <package test result>
set -eu
PINNED=$1 LATEST=$2 RESULT=$3

issue=$(gh issue list --state open --limit 200 --json number,title,author \
    --jq '[.[] | select(.author.is_bot and (.title | test("^croc .* is out, croc-login pins ")))][0].number // empty')

if [ "$PINNED" = "$LATEST" ]; then
    echo "croc $PINNED is the latest release"
    [ -z "$issue" ] || gh issue close "$issue" --comment "croc-login now installs croc $PINNED, the latest release."
    exit 0
fi

if [ "$RESULT" = success ]; then
    tests="The package tests passed with croc $LATEST on Ubuntu 24.04 and Rocky Linux 9, amd64 and arm64: [run and logs]($RUN_URL)."
else
    tests="**The package tests did not pass with croc $LATEST** (result: $RESULT): [run and logs]($RUN_URL)."
fi
title="croc $LATEST is out, croc-login pins $PINNED"
body="The README and the package tests install croc $PINNED. The latest release is [croc $LATEST](https://github.com/schollz/croc/releases/tag/v$LATEST).

$tests

Not tested: a file transfer from a browser, croc from Homebrew, croc-web built from source for arm64, and systemd credentials, which need a VM.

To move to it, read croc's release notes, then run this and open a pull request with the result:

\`\`\`sh
test/croc/version.sh $LATEST
test/packages/run.sh
\`\`\`

The \`croc\` workflow keeps this issue up to date, and closes it once the version on \`main\` is current."

if [ -n "$issue" ]; then
    gh issue edit "$issue" --title "$title" --body "$body"
else
    gh issue create --title "$title" --body "$body"
fi
