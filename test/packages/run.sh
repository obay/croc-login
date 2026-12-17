#!/bin/sh
# Builds the .deb and .rpm with GoReleaser (snapshot, nothing published) and
# installs each in a throwaway container with systemd as PID 1:
# Ubuntu 24.04 and Rocky Linux 9, on amd64 and arm64.
# Logs go to test/packages/evidence/. Needs goreleaser and docker.
#
#   test/packages/run.sh                 # all four
#   test/packages/run.sh ubuntu arm64    # one
set -eu
cd "$(dirname "$0")/../.."
EVIDENCE=test/packages/evidence
mkdir -p "$EVIDENCE"
# Keep buildx state out of ~/.docker, which may be read-only here.
export BUILDX_CONFIG="${BUILDX_CONFIG:-${TMPDIR:-/tmp}/croc-login-buildx}"

if [ "${SKIP_BUILD:-}" != 1 ]; then
    goreleaser release --snapshot --clean --skip=publish
fi

image() { # distro arch
    case $1 in
        ubuntu) printf 'FROM ubuntu:24.04\nRUN apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -q systemd systemd-sysv >/dev/null\nCMD ["/sbin/init"]\n' ;;
        rocky)  printf 'FROM rockylinux/rockylinux:9\nRUN dnf install -y -q systemd >/dev/null\nCMD ["/usr/sbin/init"]\n' ;;
    esac | docker build -q --platform "linux/$2" -t "croc-login-test-$1:$2" - >/dev/null
}

one() { # distro arch
    distro=$1 arch=$2 name="croc-login-test-$1-$2"
    case $distro in
        ubuntu) pkg=$(ls dist/croc-login_*_linux_"$arch".deb) ;;
        rocky)  pkg=$(ls dist/croc-login_*_linux_"$arch".rpm) ;;
    esac
    image "$distro" "$arch"
    docker rm -f "$name" >/dev/null 2>&1 || true
    docker run -d --name "$name" --platform "linux/$arch" --privileged --cgroupns=private \
        --tmpfs /run --tmpfs /run/lock "croc-login-test-$distro:$arch" >/dev/null
    trap 'docker rm -f "$name" >/dev/null 2>&1 || true' EXIT
    until docker exec "$name" systemctl is-system-running 2>/dev/null | grep -qE 'running|degraded'; do sleep 1; done
    docker exec "$name" mkdir /pkg
    docker cp "$pkg" "$name:/pkg/"
    docker cp test/packages/check.sh "$name:/check.sh"
    log="$EVIDENCE/$distro-$arch.log"
    status=0
    docker exec "$name" sh /check.sh >"$log" 2>&1 || status=$?
    docker rm -f "$name" >/dev/null
    trap - EXIT
    tail -1 "$log"
    return $status
}

if [ $# -eq 2 ]; then
    one "$1" "$2"
else
    rc=0
    for d in ubuntu rocky; do for a in amd64 arm64; do one $d $a || rc=1; done; done
    exit $rc
fi
