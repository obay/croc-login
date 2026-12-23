#!/bin/sh
# Runs as root on a fresh Ubuntu 24.04 server, with the snapshot croc-login
# binary in /pkg/croc-login. Installs Homebrew, croc and croc-login as the user
# named in $1, sets up the server with "croc-login setup" and the example
# values, and checks the sign-in page through nginx.
set -eu

CROC=11.7.4
BREW_USER=$1
PREFIX=/home/linuxbrew/.linuxbrew
SRC=$(cd "$(dirname "$0")" && pwd)

step() { printf '\n==> %s\n' "$*"; }
fail() { printf 'FAIL: %s\n' "$*"; exit 1; }
pass() { printf 'ok: %s\n' "$*"; }
as_user() { sudo -u "$BREW_USER" -H env NONINTERACTIVE=1 HOMEBREW_NO_AUTO_UPDATE=1 HOMEBREW_NO_ENV_HINTS=1 PATH="$PREFIX/bin:$PATH" "$@"; }

. /etc/os-release
step "System: $PRETTY_NAME, $(uname -m), systemd $(systemctl --version | head -1 | cut -d' ' -f2)"
export DEBIAN_FRONTEND=noninteractive NEEDRESTART_SUSPEND=1
apt-get update -qq
apt-get install -y -q nginx curl git build-essential procps file openssl ca-certificates >/dev/null

step "Homebrew, croc and croc-login"
curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh -o /tmp/brew-install.sh
as_user bash /tmp/brew-install.sh >/tmp/brew-install.log 2>&1 || { tail -20 /tmp/brew-install.log; fail "Homebrew did not install"; }
as_user brew install croc >/tmp/brew-croc.log 2>&1 || { tail -20 /tmp/brew-croc.log; fail "croc did not install"; }
as_user brew install --cask obay/tap/croc-login >/tmp/brew-login.log 2>&1 || { tail -20 /tmp/brew-login.log; fail "croc-login did not install"; }
as_user croc --version
# The released cask may be older than the code under test: put the snapshot
# binary where the cask keeps its own.
CASK=$(readlink -f $PREFIX/bin/croc-login)
echo "cask binary: $CASK, replaced by the snapshot under test"
install -o "$BREW_USER" -m 755 /pkg/croc-login "$CASK"

step "croc-web $CROC and a certificate"
cd /root
BASE=https://github.com/schollz/croc/releases/download/v$CROC
curl -fsSLO "$BASE/croc-web_v${CROC}_Linux-amd64.tar.gz"
curl -fsSLO "$BASE/croc_v${CROC}_checksums.txt"
sha256sum --check --ignore-missing "croc_v${CROC}_checksums.txt"
mkdir -p /opt/croc/tls
tar -xzf "croc-web_v${CROC}_Linux-amd64.tar.gz" -C /opt/croc --no-same-owner croc-web
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=files.example.com \
    -keyout /opt/croc/tls/key.pem -out /opt/croc/tls/cert.pem 2>/dev/null
ip addr add 10.0.0.5/32 dev lo

step "$PREFIX/bin/croc-login setup --site files.example.com --relay 10.0.0.5 --user ada"
# Keep even a throwaway password out of the committed log.
$PREFIX/bin/croc-login setup --site files.example.com --relay 10.0.0.5 --user ada >/root/setup.log 2>&1 && status=0 || status=$?
sed "s/$(cat /opt/croc/password)/<the password>/" /root/setup.log
[ $status = 0 ] || {
    journalctl -u croc-relay -u croc-web -u croc-login -u nginx --no-pager | tail -30; fail "setup failed"; }

step "The files are the ones in deploy/"
for f in homebrew/croc-relay.service croc-web.service homebrew/croc-login.service; do
    cmp "$SRC/deploy/$f" "/etc/systemd/system/$(basename $f)" || fail "$f differs"
    pass "deploy/$f"
done
cmp "$SRC/deploy/croc.conf" /etc/nginx/conf.d/croc.conf || fail "croc.conf differs"
pass "deploy/croc.conf"
for s in croc-relay croc-web croc-login nginx; do
    [ "$(systemctl is-active $s) $(systemctl is-enabled $s)" = "active enabled" ] || fail "$s is not active and enabled"
    pass "$s active, enabled"
done

step "Sign-in page through nginx"
C="curl -sk --resolve files.example.com:443:127.0.0.1"
U=https://files.example.com
for p in /config.js '/ws?relay=0&port=9009'; do
    code=$($C -o /dev/null -w '%{http_code}' "$U$p")
    [ "$code" = 401 ] || fail "signed-out $p gave $code"
    pass "signed-out GET $p: $code"
done
cookie=$($C -D - -o /dev/null -H "Origin: $U" --data-urlencode username=ada \
    --data-urlencode "password=$(cat /opt/croc/password)" --data-urlencode next=/ $U/login |
    tr -d '\r' | sed -n 's/^[Ss]et-[Cc]ookie: \([^;]*\).*/\1/p' | head -1)
[ -n "$cookie" ] || fail "sign-in with the created password set no cookie"
pass "sign-in with the created password: session cookie"
code=$($C -o /dev/null -w '%{http_code}' -H "Cookie: $cookie" $U/config.js)
[ "$code" = 200 ] || fail "signed-in /config.js gave $code"
pass "signed-in GET /config.js: $code (croc-web)"

printf '\nALL CHECKS PASSED on %s %s, Homebrew\n' "$PRETTY_NAME" "$(uname -m)"
