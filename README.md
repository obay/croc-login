# croc-login

[![Test](https://github.com/obay/croc-login/actions/workflows/test.yml/badge.svg)](https://github.com/obay/croc-login/actions/workflows/test.yml) [![Release](https://github.com/obay/croc-login/actions/workflows/release.yml/badge.svg)](https://github.com/obay/croc-login/actions/workflows/release.yml) [![Latest release](https://img.shields.io/github/v/release/obay/croc-login)](https://github.com/obay/croc-login/releases/latest) [![Go version](https://img.shields.io/github/go-mod/go-version/obay/croc-login)](https://go.dev/) [![License: MIT](https://img.shields.io/github/license/obay/croc-login)](LICENSE) [![Homebrew](https://img.shields.io/badge/homebrew-obay%2Ftap-orange?logo=homebrew)](https://github.com/obay/homebrew-tap) [![Scoop](https://img.shields.io/badge/scoop-obay-blue)](https://github.com/obay/scoop-bucket) [![Downloads](https://img.shields.io/github/downloads/obay/croc-login/total)](https://github.com/obay/croc-login/releases)

A sign-in page in front of a self-hosted [croc](https://github.com/schollz/croc) web front end (croc-web). nginx asks croc-login about every request with `auth_request`; signed-in visitors reach croc-web, and signed-out visitors get the sign-in page instead. File data never passes through croc-login.

It is a small Go program with no dependencies outside the standard library. Its `setup` command sets up the services and the nginx site on the server.

## How it fits together

```mermaid
flowchart LR
    browser["Browser"] -- HTTPS --> nginx["nginx :443"]
    nginx -- "auth_request /check" --> login["croc-login<br/>127.0.0.1:9023"]
    login -. "401: sign-in page" .-> nginx
    nginx -- "signed in" --> web["croc-web<br/>127.0.0.1:9024"]
    web --> relay["croc relay<br/>10.0.0.5:9009"]
```

- `GET /check` answers `204` for a valid session and `401` otherwise. nginx turns the `401` into the sign-in page.
- `POST /login` checks the username and password, sets a signed session cookie and sends the visitor back to the page they asked for.
- Sessions last 12 hours. They are signed with a key made at startup, so nothing is stored on disk and a restart signs everyone out.
- Sign-in is refused from other sites (the `Origin` header must match), the redirect after sign-in only goes to a path on the same site, and the sign-in page sends a strict Content Security Policy.
- A wrong password is answered after one second, and at most four wrong attempts are handled at once; the rest are told to wait.

## Requirements

- nginx with the `auth_request` module (included in the Ubuntu and Debian `nginx` packages).
- [croc and croc-web](https://github.com/schollz/croc/releases) 11.7.4 or later, running as in [`deploy/`](deploy/), and croc 11.7.4 or later on the receiving computer.
- Go 1.25 or newer, only to build from source.

## Install

### On the Linux server, with apt or dnf

Every [release](https://github.com/obay/croc-login/releases/latest) from v0.2.0 on has a `.deb` and an `.rpm` for Linux amd64 and arm64. The commands below look up the latest release and install it; for a specific one, set `VERSION` yourself, as in `VERSION=0.2.0`. On Debian or Ubuntu:

```sh
LATEST=$(curl -fsSL -o /dev/null -w '%{url_effective}' https://github.com/obay/croc-login/releases/latest)
VERSION=${LATEST##*/v}
BASE=https://github.com/obay/croc-login/releases/download/v$VERSION
curl -fLO "$BASE/croc-login_${VERSION}_linux_amd64.deb"
curl -fL "$BASE/checksums.txt" -o croc-login_checksums.txt
sha256sum --check --ignore-missing croc-login_checksums.txt
sudo apt install "./croc-login_${VERSION}_linux_amd64.deb"
```

On Fedora, Rocky Linux or RHEL, download `croc-login_${VERSION}_linux_amd64.rpm` the same way and run `sudo dnf install "./croc-login_${VERSION}_linux_amd64.rpm"`. On an arm64 server, use the `linux_arm64` package.

The package puts `croc-login` in `/opt/croc` and its unit in `/usr/lib/systemd/system/croc-login.service`, and copies the example nginx site and the croc-web and relay units to `/usr/share/croc-login/`. It also installs nginx, as a recommended package. It does not enable or start anything, and it adds no nginx site: croc-login needs a password, a username and your hostname first. The install prints the next steps, which end with the [setup command](#deploy). croc and croc-web still come from croc's release, in `/opt/croc`, as below; on arm64, croc-web has to be [built from source](#croc-web-on-an-arm64-server).

Removing the package stops and disables croc-login. Installing a newer package restarts croc-login if it is running, which signs everyone out.

### On the Linux server, from the archives

Every [release](https://github.com/obay/croc-login/releases/latest) has archives for Linux, macOS and Windows on amd64 and arm64, with `checksums.txt`. Each archive holds the `croc-login` binary, this README, the license and the [`deploy/`](deploy/) files. On the server, install croc and croc-web, then the latest croc-login:

```sh
CROC=11.7.5
BASE=https://github.com/schollz/croc/releases/download/v$CROC
curl -fLO "$BASE/croc_v${CROC}_Linux-64bit.tar.gz"
curl -fLO "$BASE/croc-web_v${CROC}_Linux-amd64.tar.gz"
curl -fLO "$BASE/croc_v${CROC}_checksums.txt"
sha256sum --check --ignore-missing "croc_v${CROC}_checksums.txt"

LATEST=$(curl -fsSL -o /dev/null -w '%{url_effective}' https://github.com/obay/croc-login/releases/latest)
VERSION=${LATEST##*/v}
BASE=https://github.com/obay/croc-login/releases/download/v$VERSION
curl -fLO "$BASE/croc-login_${VERSION}_linux_amd64.tar.gz"
curl -fL "$BASE/checksums.txt" -o croc-login_checksums.txt
sha256sum --check --ignore-missing croc-login_checksums.txt

sudo mkdir -p /opt/croc
sudo tar -xzf "croc_v${CROC}_Linux-64bit.tar.gz" -C /opt/croc --no-same-owner croc
sudo tar -xzf "croc-web_v${CROC}_Linux-amd64.tar.gz" -C /opt/croc --no-same-owner croc-web
tar -xzf "croc-login_${VERSION}_linux_amd64.tar.gz"
sudo install -m 755 croc-login /opt/croc/croc-login
```

Every checksum line must say `OK`.

On an arm64 server, use croc's `Linux-ARM64` archive and croc-login's `linux_arm64` archive, and leave out the two croc-web lines: croc publishes croc-web for Linux amd64 only, so [build croc-web from source](#croc-web-on-an-arm64-server).

### On the Linux server, with Homebrew

If the server has [Homebrew](https://brew.sh/), which on Linux installs into `/home/linuxbrew/.linuxbrew`, install croc and croc-login with it, as the user that runs Homebrew:

```sh
brew install croc
brew install --cask obay/tap/croc-login
croc --version
```

croc-web has no Homebrew package, so it still comes from croc's release, in `/opt/croc`. Use the version that `croc --version` shows. This download is for amd64; on an arm64 server, [build croc-web from source](#croc-web-on-an-arm64-server) instead.

```sh
CROC=11.7.5
BASE=https://github.com/schollz/croc/releases/download/v$CROC
curl -fLO "$BASE/croc-web_v${CROC}_Linux-amd64.tar.gz"
curl -fLO "$BASE/croc_v${CROC}_checksums.txt"
sha256sum --check --ignore-missing "croc_v${CROC}_checksums.txt"
sudo mkdir -p /opt/croc
sudo tar -xzf "croc-web_v${CROC}_Linux-amd64.tar.gz" -C /opt/croc --no-same-owner croc-web
```

The [setup command](#deploy) then uses the units in [`deploy/homebrew/`](deploy/homebrew/) for croc and croc-login.

### croc-web on an arm64 server

croc's releases have no croc-web for arm64, so build it from the source archive of the same release. You need `git`, `make`, Go 1.21 or newer (it downloads the Go version croc asks for) and Node.js 24.15 or newer in the 24 series, or 26 or newer. The build can run on the server or on any other Linux computer:

```sh
CROC=11.7.5
BASE=https://github.com/schollz/croc/releases/download/v$CROC
curl -fLO "$BASE/croc_v${CROC}_src.tar.gz"
curl -fL "$BASE/croc_v${CROC}_checksums.txt" -o croc_checksums.txt
grep "_src.tar.gz" croc_checksums.txt | sha256sum --check
tar -xzf "croc_v${CROC}_src.tar.gz"
GOOS=linux GOARCH=arm64 make -C "croc-v${CROC}" build-web
```

The program is `croc-web` in the `croc-v${CROC}` folder. If you built it elsewhere, copy it to the server first. Then, on the server:

```sh
sudo mkdir -p /opt/croc
sudo install -m 755 "croc-v${CROC}/croc-web" /opt/croc/croc-web
```

### Homebrew (macOS)

```sh
brew install --cask obay/tap/croc-login
```

### Scoop (Windows)

```sh
scoop bucket add obay https://github.com/obay/scoop-bucket
scoop install obay/croc-login
```

### Build from source

```sh
git clone https://github.com/obay/croc-login.git
cd croc-login
go build -o croc-login .
```

To build on one machine for a Linux server: `GOOS=linux GOARCH=amd64 go build -o croc-login .`

## Test

```sh
go test ./...
```

The Go tests cover the setup command and the sign-in page. The sign-in test goes through the handler and checks the signed-out answer, that the sign-in page keeps the link the visitor followed, that a wrong password and a cross-site sign-in are refused, that a good sign-in sets a secure cookie, that forged and expired sessions are refused, and that the redirect cannot leave the site. GitHub Actions runs it, with `gofmt` and `go vet`, on every push to `main` and every pull request.

`test/packages/run.sh` builds the `.deb` and `.rpm` with GoReleaser and installs each in a throwaway Ubuntu 24.04 and Rocky Linux 9 container, on amd64 and arm64, with systemd running. It checks that nothing is enabled or started, runs the setup command with the example values (on arm64, which has no croc-web download, it follows the steps by hand), signs in through nginx, and removes the package. Docker cannot give systemd credentials to a unit, so in the container croc-login reads the password file directly; everything else runs as packaged. The same `check.sh` has also passed on a fresh Ubuntu 24.04 VM, where the unit runs exactly as packaged, and `test/packages/homebrew.sh` checks the setup command there with croc and croc-login from Homebrew. `run.sh` needs `goreleaser` and Docker; the logs of the last run are in [`test/packages/evidence/`](test/packages/evidence/).

The install commands use a croc version that these tests passed with, not the latest one. `test/croc/version.sh` prints it, and `test/croc/version.sh X.Y.Z` sets it in this README and in the tests. Once a week the [`croc` workflow](.github/workflows/croc.yml) looks for a newer croc release, runs the package tests with it, and opens an issue with the result.

## Configure

croc-login reads three environment variables:

| Variable              | Example              | Meaning                                                        |
| --------------------- | -------------------- | -------------------------------------------------------------- |
| `LISTEN`              | `127.0.0.1:9023`     | Address to listen on. Keep it on loopback; only nginx asks it. |
| `LOGIN_USER`          | `ada`                | The one username that may sign in.                             |
| `LOGIN_PASSWORD_FILE` | `/opt/croc/password` | File holding the password, at least 12 characters.             |

## Deploy

On Ubuntu, or another Linux server with systemd and nginx, `croc-login setup` writes the services and the nginx site, creates the password, and starts everything:

1. Install croc, croc-web, croc-login and nginx as above, and put the TLS certificate and key in `/opt/croc/tls/` as `cert.pem` and `key.pem`. Links work too, for example to certbot's `fullchain.pem` and `privkey.pem`. On Fedora, Rocky Linux or RHEL, let SELinux allow nginx to reach croc-login and croc-web: `sudo setsebool -P httpd_can_network_connect 1`.
2. Run setup with your hostname, the server's private IPv4 address for the relay, and the username you want:

   ```sh
   sudo /opt/croc/croc-login setup --site files.example.com --relay 10.0.0.5 --user ada
   ```

   With Homebrew, the program is `/home/linuxbrew/.linuxbrew/bin/croc-login`.

3. Save the password it prints in your password manager. It is shown once. To choose your own, write it to `/opt/croc/password` before you run setup, which keeps a password that is already there.
4. Open `https://files.example.com/`, sign in, and send a file. On the receiving computer, run `CROC_SECRET="<code words>" croc --relay 10.0.0.5:9009`, with the words after `code=` in the share link.

Setup ends by checking that a signed-out visitor gets `401`. Run it again to change the hostname, the address or the username: it keeps the password, and if a file it replaces was different, it keeps the old one next to it, ending in `.bak`. Running it again signs everyone out. If nginx refuses the new site, setup puts the old one back.

### By hand

Setup writes the files in this repository's `deploy/` folder with your values in them, so you can also do it yourself.

[`deploy/`](deploy/) holds a working setup for Ubuntu with systemd and nginx, using example values: the site `files.example.com`, the relay's private address `10.0.0.5` and the user `ada`. Replace them with your own.

| File                        | What it runs                                                             |
| --------------------------- | ------------------------------------------------------------------------ |
| `deploy/croc.conf`          | nginx site on port 443: TLS, the sign-in check and the proxy to croc-web |
| `deploy/croc-login.service` | croc-login on `127.0.0.1:9023`, password passed as a systemd credential  |
| `deploy/croc-web.service`   | croc-web on `127.0.0.1:9024`, pointed at the relay                       |
| `deploy/croc-relay.service` | the croc relay, on the private address only                              |

[`deploy/homebrew/`](deploy/homebrew/) holds the two units that change when croc and croc-login are installed with Homebrew on the server. They run the programs from `/home/linuxbrew/.linuxbrew/bin`, and replace `ProtectHome=yes` with `ProtectHome=tmpfs` and `BindReadOnlyPaths=/home/linuxbrew/.linuxbrew`: the service sees an empty `/home` with only Homebrew's folder in it, read-only. croc-web, the password and the TLS files stay in `/opt/croc`.

| File                                 | What it runs                                         |
| ------------------------------------ | ---------------------------------------------------- |
| `deploy/homebrew/croc-login.service` | croc-login from Homebrew, otherwise as `deploy/`     |
| `deploy/homebrew/croc-relay.service` | the croc relay from Homebrew, otherwise as `deploy/` |

1. Install the programs as above, and put the TLS certificate and key in `/opt/croc/tls/` as `cert.pem` and `key.pem`.
2. Write the password, at least 12 characters, to `/opt/croc/password`, readable by root only: `sudo install -m 600 /dev/null /opt/croc/password`, then edit it.
3. Copy the units to `/etc/systemd/system/`: with the `.deb` or `.rpm`, `croc-login.service` is already installed, so copy only `croc-relay.service` and `croc-web.service` from `/usr/share/croc-login/`, and set your username with `sudo systemctl edit croc-login`, adding `[Service]` and `Environment=LOGIN_USER=<your username>`; with Homebrew, `deploy/homebrew/croc-relay.service`, `deploy/homebrew/croc-login.service` and `deploy/croc-web.service`; otherwise the three in `deploy/`. Then run `sudo systemctl daemon-reload && sudo systemctl enable --now croc-relay croc-web croc-login`.
4. Copy `croc.conf` to `/etc/nginx/conf.d/`, then run `sudo nginx -t && sudo systemctl reload nginx`. On Fedora, Rocky Linux or RHEL, where nginx is not enabled after install, run `sudo systemctl enable --now nginx` instead, and let SELinux allow nginx to reach croc-login and croc-web: `sudo setsebool -P httpd_can_network_connect 1`.
5. Check that a signed-out visitor gets nothing: `curl -s -o /dev/null -w '%{http_code}\n' https://files.example.com/config.js` must print `401`.
6. Open `https://files.example.com/`, sign in, and send a file, as above.

### Ports and updates

Keep nginx on port 443. croc-login refuses a sign-in whose `Origin` does not match `Host`, and nginx's `$host` leaves out the port, so on any other port every sign-in is refused. If you need another port, use `$http_host` instead of `$host` in the `/login` block.

Update croc and croc-web together, to the same version. Restarting croc-relay stops transfers that are in progress, and restarting croc-login signs everyone out.

**croc and croc-web in `/opt/croc`**, on a server without Homebrew, whether croc-login came from a package or an archive. Download both again and restart them. The version below is the one tested with croc-login:

```sh
CROC=11.7.5
BASE=https://github.com/schollz/croc/releases/download/v$CROC
curl -fLO "$BASE/croc_v${CROC}_Linux-64bit.tar.gz"
curl -fLO "$BASE/croc-web_v${CROC}_Linux-amd64.tar.gz"
curl -fLO "$BASE/croc_v${CROC}_checksums.txt"
sha256sum --check --ignore-missing "croc_v${CROC}_checksums.txt"
sudo tar -xzf "croc_v${CROC}_Linux-64bit.tar.gz" -C /opt/croc --no-same-owner croc
sudo tar -xzf "croc-web_v${CROC}_Linux-amd64.tar.gz" -C /opt/croc --no-same-owner croc-web
sudo systemctl restart croc-relay croc-web
```

Both checksum lines must say `OK`. On an arm64 server, use croc's `Linux-ARM64` archive, leave out the two croc-web lines, and [build croc-web from source](#croc-web-on-an-arm64-server) again before the restart.

**croc-login, installed with a package.** [Install the newer package](#on-the-linux-server-with-apt-or-dnf) the same way as the first one. It restarts croc-login itself.

**croc-login, installed from the archives.** Run the croc-login commands in [the install steps](#on-the-linux-server-from-the-archives) again, from `LATEST=` on, then `sudo systemctl restart croc-login`.

**With Homebrew.** Run `brew upgrade croc croc-login`, then `croc --version`. Homebrew does not update croc-web, so run [its download commands](#on-the-linux-server-with-homebrew) again with `CROC` set to the version that `croc --version` shows, or build it from source again on arm64. Then run `sudo systemctl restart croc-relay croc-web croc-login`.

## Limits

- **It protects the website, not the relay.** Anyone who can reach the relay's address can still use it with the croc command line. Keep the relay on a private network, or behind a firewall.
- **`croc store` does not work** through the sign-in page.
- **One user.** There is one username and one password; there are no accounts, roles or sign-out button.
- **The receiver must pass `--relay`, and the code in `CROC_SECRET`.** Someone receiving on the command line runs `CROC_SECRET="<code words>" croc --relay 10.0.0.5:9009`. croc refuses the code as an argument, as in `croc <code words>`, unless classic mode is on. Without `--relay`, even when given the whole share link, croc asks the website for its relay settings; the website is behind the sign-in page, so croc stops with `HTTP 401`.
- **A restart signs everyone out**, because the session key lives only in memory.

## License

[MIT](LICENSE)
