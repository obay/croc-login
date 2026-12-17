#!/bin/sh
# Runs inside a fresh Ubuntu or Rocky Linux container with systemd as PID 1.
# Installs the croc-login package from /pkg, checks that nothing is enabled or
# started, follows the documented setup steps with the example values, and
# checks the sign-in page through nginx. Then removes the package.
set -eu

CROC=11.7.4
PASSWORD='correct horse battery'

step() { printf '\n==> %s\n' "$*"; }
fail() { printf 'FAIL: %s\n' "$*"; exit 1; }
pass() { printf 'ok: %s\n' "$*"; }

. /etc/os-release
step "System: $PRETTY_NAME, $(uname -m), systemd $(systemctl --version | head -1 | cut -d' ' -f2)"

if command -v apt-get >/dev/null; then
    export DEBIAN_FRONTEND=noninteractive
    PKG=$(ls /pkg/*.deb)
    step "apt install $(basename "$PKG")"
    apt-get update -qq
    apt-get install -y -q "$PKG" 2>&1 | grep -v '^\(Get\|Fetched\|Reading\|Building\|Selecting\|Preparing\)' || true
    dpkg -s croc-login >/dev/null || fail "croc-login is not installed"
    install_deps() { apt-get install -y -q nginx curl openssl ca-certificates iproute2 >/dev/null; }
    remove_pkg() { apt-get remove -y -q croc-login; }
else
    PKG=$(ls /pkg/*.rpm)
    step "dnf install $(basename "$PKG")"
    dnf install -y -q "$PKG"
    rpm -q croc-login >/dev/null || fail "croc-login is not installed"
    install_deps() { dnf install -y -q nginx curl openssl iproute tar >/dev/null; }
    remove_pkg() { dnf remove -y -q croc-login; }
fi
pass "package installed"

step "Installed files"
test -x /opt/croc/croc-login || fail "/opt/croc/croc-login missing"
/opt/croc/croc-login -h >/dev/null 2>&1 || true
for f in /usr/lib/systemd/system/croc-login.service \
         /usr/share/croc-login/croc.conf \
         /usr/share/croc-login/croc-web.service \
         /usr/share/croc-login/croc-relay.service; do
    test -f "$f" || fail "$f missing"
    pass "$f"
done
test ! -e /etc/nginx/conf.d/croc.conf || fail "the package must not install an nginx site"
pass "no nginx site installed"

step "Nothing enabled or started"
state=$(systemctl is-enabled croc-login 2>/dev/null || true)
[ "$state" = disabled ] || fail "croc-login is $state, expected disabled"
pass "croc-login is-enabled: $state"
state=$(systemctl is-active croc-login 2>/dev/null || true)
[ "$state" = inactive ] || fail "croc-login is $state, expected inactive"
pass "croc-login is-active: $state"

step "Documented setup with the example values"
install_deps
case $(uname -m) in
    x86_64)  CROC_ARCH=Linux-64bit;  WEB_ARCH=Linux-amd64 ;;
    aarch64) CROC_ARCH=Linux-ARM64;  WEB_ARCH=Linux-ARM64 ;;
esac
cd /root
BASE=https://github.com/schollz/croc/releases/download/v$CROC
curl -fsSLO "$BASE/croc_v${CROC}_${CROC_ARCH}.tar.gz"
curl -fsSLO "$BASE/croc-web_v${CROC}_${WEB_ARCH}.tar.gz"
curl -fsSLO "$BASE/croc_v${CROC}_checksums.txt"
sha256sum --check --ignore-missing "croc_v${CROC}_checksums.txt"
tar -xzf "croc_v${CROC}_${CROC_ARCH}.tar.gz" -C /opt/croc --no-same-owner croc
tar -xzf "croc-web_v${CROC}_${WEB_ARCH}.tar.gz" -C /opt/croc --no-same-owner croc-web

# The relay's private address, on loopback in the container.
ip addr add 10.0.0.5/32 dev lo

install -m 600 /dev/null /opt/croc/password
printf '%s\n' "$PASSWORD" > /opt/croc/password

mkdir -p /opt/croc/tls
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=files.example.com \
    -keyout /opt/croc/tls/key.pem -out /opt/croc/tls/cert.pem 2>/dev/null

mkdir -p /etc/systemd/system/croc-login.service.d
printf '[Service]\nEnvironment=LOGIN_USER=ada\n' > /etc/systemd/system/croc-login.service.d/override.conf

cp /usr/share/croc-login/croc-relay.service /usr/share/croc-login/croc-web.service /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now croc-relay croc-web croc-login

cp /usr/share/croc-login/croc.conf /etc/nginx/conf.d/
# Ubuntu's default site also answers on port 80 only; nothing to remove.
nginx -t
systemctl enable nginx >/dev/null 2>&1 || true
systemctl restart nginx
sleep 2
for s in croc-relay croc-web croc-login nginx; do
    [ "$(systemctl is-active $s)" = active ] || { journalctl -u $s --no-pager | tail -20; fail "$s not active"; }
    pass "$s active"
done

step "Sign-in page through nginx"
C="curl -sk --resolve files.example.com:443:127.0.0.1"
U=https://files.example.com

code=$($C -o /dev/null -w '%{http_code}' $U/config.js)
[ "$code" = 401 ] || fail "signed-out /config.js gave $code"
pass "signed-out GET /config.js: $code"

$C $U/ | grep -q 'name="password"' || fail "signed-out / has no sign-in form"
pass "signed-out GET / shows the sign-in form"

code=$($C -o /dev/null -w '%{http_code}' -H "Origin: $U" \
    --data-urlencode username=ada --data-urlencode password=wrong-password-x --data-urlencode next=/ $U/login)
[ "$code" != 303 ] || fail "wrong password signed in"
pass "wrong password refused: $code"

hdr=$($C -D - -o /dev/null -H "Origin: $U" \
    --data-urlencode username=ada --data-urlencode "password=$PASSWORD" --data-urlencode next=/ $U/login)
echo "$hdr" | grep -q '^HTTP/[0-9.]* 303' || fail "sign-in did not redirect: $hdr"
cookie=$(echo "$hdr" | tr -d '\r' | sed -n 's/^[Ss]et-[Cc]ookie: \([^;]*\).*/\1/p' | head -1)
[ -n "$cookie" ] || fail "sign-in set no cookie"
pass "sign-in: 303 and a session cookie"

code=$($C -o /dev/null -w '%{http_code}' -H "Cookie: $cookie" $U/config.js)
[ "$code" = 200 ] || fail "signed-in /config.js gave $code"
pass "signed-in GET /config.js: $code (croc-web)"

step "Remove the package"
remove_pkg
[ ! -e /opt/croc/croc-login ] || fail "binary left behind"
state=$(systemctl is-active croc-login 2>/dev/null || true)
[ "$state" != active ] || fail "croc-login still active after removal"
pass "removed; croc-login is $state"

printf '\nALL CHECKS PASSED on %s %s\n' "$PRETTY_NAME" "$(uname -m)"
