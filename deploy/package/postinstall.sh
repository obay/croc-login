#!/bin/sh
# croc-login package: after install or upgrade.
# Never enables or starts croc-login: it needs a password, a user and a
# hostname first. On an upgrade, restarts it only if it is already running.
set -e

if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
    systemctl daemon-reload || true
fi

# deb: "configure <old-version>" on upgrade; rpm: $1 is 2 or more on upgrade.
upgrade=no
case "${1:-}" in
    configure) [ -n "${2:-}" ] && upgrade=yes ;;
    [2-9]*) upgrade=yes ;;
esac

if [ "$upgrade" = yes ]; then
    if [ -d /run/systemd/system ]; then
        systemctl try-restart croc-login.service || true
    fi
    exit 0
fi

cat <<'MSG'

croc-login is installed in /opt/croc. It is not enabled or started.
To finish setup:

  1. Install croc and croc-web in /opt/croc.
  2. Put the TLS certificate and key in /opt/croc/tls/ as cert.pem and
     key.pem.
  3. Write the services and the nginx site, create the password, and start
     everything, with your hostname, this server's private address and the
     username you want:
       sudo /opt/croc/croc-login setup --site files.example.com --relay 10.0.0.5 --user ada

To do it by hand instead, the example files are in /usr/share/croc-login.
See https://github.com/obay/croc-login#deploy

MSG
exit 0
