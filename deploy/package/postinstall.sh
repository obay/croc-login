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
Example files are in /usr/share/croc-login. To finish setup:

  1. Write the password, at least 12 characters, readable by root only:
       sudo install -m 600 /dev/null /opt/croc/password
       sudoedit /opt/croc/password
  2. Set the username (the unit's example is ada):
       sudo systemctl edit croc-login
     and add:
       [Service]
       Environment=LOGIN_USER=<your username>
  3. Install croc and croc-web in /opt/croc, then copy their units from
     /usr/share/croc-login/ to /etc/systemd/system/ and replace the relay
     address 10.0.0.5 and files.example.com with your own.
  4. Copy /usr/share/croc-login/croc.conf to /etc/nginx/conf.d/, replace
     files.example.com with your hostname, and put the TLS certificate and
     key in /opt/croc/tls/ as cert.pem and key.pem.
  5. Start everything:
       sudo systemctl daemon-reload
       sudo systemctl enable --now croc-relay croc-web croc-login
       sudo nginx -t && sudo systemctl reload nginx

See https://github.com/obay/croc-login#deploy

MSG
exit 0
