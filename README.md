# croc-login

A sign-in page in front of a self-hosted [croc](https://github.com/schollz/croc) web front end (croc-web). nginx asks croc-login about every request with `auth_request`; signed-in visitors reach croc-web, and signed-out visitors get the sign-in page instead. File data never passes through croc-login.

It is one Go file with no dependencies outside the standard library.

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

- Go 1.25 or newer, to build.
- nginx with the `auth_request` module (included in the Ubuntu and Debian `nginx` packages).
- croc and croc-web, running as in [`deploy/`](deploy/).

## Build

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

The test signs in through the handler and checks the signed-out answer, that the sign-in page keeps the link the visitor followed, that a wrong password and a cross-site sign-in are refused, that a good sign-in sets a secure cookie, that forged and expired sessions are refused, and that the redirect cannot leave the site. GitHub Actions runs it, with `gofmt` and `go vet`, on every push to `main` and every pull request.

## Configure

croc-login reads three environment variables:

| Variable              | Example              | Meaning                                                        |
| --------------------- | -------------------- | -------------------------------------------------------------- |
| `LISTEN`              | `127.0.0.1:9023`     | Address to listen on. Keep it on loopback; only nginx asks it. |
| `LOGIN_USER`          | `ada`                | The one username that may sign in.                             |
| `LOGIN_PASSWORD_FILE` | `/opt/croc/password` | File holding the password, at least 12 characters.             |

## Deploy

[`deploy/`](deploy/) holds a working setup for Ubuntu with systemd and nginx, using example values: the site `files.example.com`, the relay's private address `10.0.0.5` and the user `ada`. Replace them with your own.

| File                        | What it runs                                                             |
| --------------------------- | ------------------------------------------------------------------------ |
| `deploy/croc.conf`          | nginx site on port 443: TLS, the sign-in check and the proxy to croc-web |
| `deploy/croc-login.service` | croc-login on `127.0.0.1:9023`, password passed as a systemd credential  |
| `deploy/croc-web.service`   | croc-web on `127.0.0.1:9024`, pointed at the relay                       |
| `deploy/croc-relay.service` | the croc relay, on the private address only                              |

1. Put the binaries in `/opt/croc/` and the TLS certificate and key in `/opt/croc/tls/`.
2. Write the password to `/opt/croc/password`, readable by root only: `install -m 600 /dev/null /opt/croc/password`, then edit it.
3. Copy the units to `/etc/systemd/system/` and run `systemctl daemon-reload && systemctl enable --now croc-relay croc-web croc-login`.
4. Copy `croc.conf` to `/etc/nginx/conf.d/`, then run `nginx -t && systemctl reload nginx`.
5. Open `https://files.example.com/`: you should get the sign-in page.

## Limits

- **It protects the website, not the relay.** Anyone who can reach the relay's address can still use it with the croc command line. Keep the relay on a private network, or behind a firewall.
- **`croc store` does not work** through the sign-in page.
- **One user.** There is one username and one password; there are no accounts, roles or sign-out button.
- **The receiver must pass `--relay`.** Someone receiving on the command line uses `croc --relay 10.0.0.5:9009 <code>`, because the default public relay knows nothing about your transfers.
- **A restart signs everyone out**, because the session key lives only in memory.

## License

[MIT](LICENSE)
