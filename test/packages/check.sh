#!/bin/sh
# Runs inside a fresh Ubuntu or Rocky Linux container with systemd as PID 1.
# Installs the croc-login package from /pkg, checks that nothing is enabled or
# started, sets it up with the example values, and checks the sign-in page
# through nginx. Then removes the package. Where croc-web exists (amd64) the
# setup is "croc-login setup"; on arm64, by hand as in the README.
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
    install_deps() { dnf install -y -q nginx openssl iproute tar diffutils >/dev/null; }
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
# croc publishes croc-web for Linux amd64 only. On arm64 the test runs
# without croc-web: a signed-in request then reaches nginx's proxy and gets 502.
case $(uname -m) in
    x86_64)  CROC_ARCH=Linux-64bit; WEB=yes ;;
    aarch64) CROC_ARCH=Linux-ARM64; WEB=no ;;
esac
cd /root
BASE=https://github.com/schollz/croc/releases/download/v$CROC
curl -fsSLO "$BASE/croc_v${CROC}_${CROC_ARCH}.tar.gz"
[ $WEB = no ] || curl -fsSLO "$BASE/croc-web_v${CROC}_Linux-amd64.tar.gz"
curl -fsSLO "$BASE/croc_v${CROC}_checksums.txt"
sha256sum --check --ignore-missing "croc_v${CROC}_checksums.txt"
tar -xzf "croc_v${CROC}_${CROC_ARCH}.tar.gz" -C /opt/croc --no-same-owner croc
[ $WEB = no ] || tar -xzf "croc-web_v${CROC}_Linux-amd64.tar.gz" -C /opt/croc --no-same-owner croc-web
[ $WEB = yes ] || echo "note: no croc-web for $(uname -m) upstream; testing without it"

# The relay's private address, on loopback in the container.
ip addr add 10.0.0.5/32 dev lo

mkdir -p /opt/croc/tls
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=files.example.com \
    -keyout /opt/croc/tls/key.pem -out /opt/croc/tls/cert.pem 2>/dev/null

mkdir -p /etc/systemd/system/croc-login.service.d
# systemd cannot set up credentials (LoadCredential) inside a Docker
# container. Only there, pass the password file directly instead; on a VM
# the unit runs exactly as packaged.
if ! systemd-run --wait --quiet -p LoadCredential=p:/etc/hostname \
        sh -c 'test -s "$CREDENTIALS_DIRECTORY/p"' >/dev/null 2>&1; then
    echo "note: systemd credentials are unavailable here (container); croc-login reads /opt/croc/password directly"
    printf '[Service]\nLoadCredential=\nDynamicUser=no\nEnvironment=LOGIN_PASSWORD_FILE=/opt/croc/password\n' \
        > /etc/systemd/system/croc-login.service.d/container.conf
else
    echo "note: systemd credentials work; croc-login runs as packaged"
fi

SETUP="/opt/croc/croc-login setup --site files.example.com --relay 10.0.0.5 --user ada"
if [ $WEB = yes ]; then
    SERVICES="croc-relay croc-web croc-login"
    step "$SETUP"
    # Keep even a throwaway password out of the committed log.
    $SETUP >/root/setup.log 2>&1 && status=0 || status=$?
    PASSWORD=$(cat /opt/croc/password)
    sed "s/$PASSWORD/<the password>/" /root/setup.log
    [ $status = 0 ] || { journalctl -u croc-relay -u croc-web -u croc-login -u nginx --no-pager | tail -30; fail "setup failed"; }
    [ "$(stat -c '%a %U' /opt/croc/password)" = "600 root" ] || fail "password file is not private to root"
    pass "password created, readable by root only"
    test ! -e /etc/systemd/system/croc-login.service || fail "setup shadowed the packaged unit"
    pass "packaged unit kept; setup added $(ls /etc/systemd/system/croc-login.service.d/10-setup.conf)"
    for f in croc-relay.service croc-web.service; do
        cmp "/usr/share/croc-login/$f" "/etc/systemd/system/$f" || fail "$f differs from the packaged file"
    done
    cmp /usr/share/croc-login/croc.conf /etc/nginx/conf.d/croc.conf || fail "croc.conf differs from the packaged file"
    pass "with the example values, setup writes exactly the packaged units and nginx site"

    step "Run setup again"
    $SETUP
    [ "$PASSWORD" = "$(cat /opt/croc/password)" ] || fail "the second run changed the password"
    pass "a second run changes nothing"
else
    SERVICES="croc-relay croc-login"
    step "Setup by hand (setup needs croc-web)"
    if $SETUP; then fail "setup ran without croc-web"; fi
    test ! -e /etc/nginx/conf.d/croc.conf || fail "a refused setup left an nginx site"
    pass "setup refuses without croc-web and changes nothing"
    install -m 600 /dev/null /opt/croc/password
    printf '%s\n' "$PASSWORD" > /opt/croc/password
    printf '[Service]\nEnvironment=LOGIN_USER=ada\n' > /etc/systemd/system/croc-login.service.d/override.conf
    cp /usr/share/croc-login/croc-relay.service /etc/systemd/system/
    systemctl daemon-reload
    systemctl enable --now $SERVICES
    cp /usr/share/croc-login/croc.conf /etc/nginx/conf.d/
    nginx -t
    systemctl enable nginx >/dev/null 2>&1 || true
    systemctl restart nginx
fi
sleep 2
for s in $SERVICES nginx; do
    [ "$(systemctl is-active $s)" = active ] || { journalctl -u $s --no-pager | tail -20; fail "$s not active"; }
    pass "$s active"
done

step "Sign-in page through nginx"
C="curl -sk --resolve files.example.com:443:127.0.0.1"
U=https://files.example.com

code=$($C -o /dev/null -w '%{http_code}' $U/config.js)
[ "$code" = 401 ] || fail "signed-out /config.js gave $code"
pass "signed-out GET /config.js: $code"

$C -H 'Accept: text/html' $U/ | grep -q 'name="password"' || fail "signed-out / has no sign-in form"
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
if [ $WEB = yes ]; then
    [ "$code" = 200 ] || fail "signed-in /config.js gave $code"
    pass "signed-in GET /config.js: $code (croc-web)"
else
    [ "$code" = 502 ] || fail "signed-in /config.js gave $code, expected 502 without croc-web"
    pass "signed-in GET /config.js: $code (passed the sign-in check; no croc-web to answer)"
fi

step "Remove the package"
remove_pkg
[ ! -e /opt/croc/croc-login ] || fail "binary left behind"
state=$(systemctl is-active croc-login 2>/dev/null || true)
[ "$state" != active ] || fail "croc-login still active after removal"
pass "removed; croc-login is $state"

printf '\nALL CHECKS PASSED on %s %s\n' "$PRETTY_NAME" "$(uname -m)"
