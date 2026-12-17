#!/bin/sh
# croc-login package: before removal. Stops and disables croc-login on a
# real removal only, not on an upgrade.
set -e

# deb: "remove" or "purge"; rpm: $1 is 0 on removal, 1 on upgrade.
case "${1:-}" in
    remove|purge|0) ;;
    *) exit 0 ;;
esac

if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
    systemctl disable --now croc-login.service 2>/dev/null || true
fi
exit 0
