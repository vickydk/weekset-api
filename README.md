# Weekset API

The API behind [Weekset](https://github.com/vickydk/weekset), the training record a trainer and a client share.

It keeps the hours, the sessions, the session logs and the balance, and it decides who may read them. A workout note is for the client and their trainer. A trainer who covers a session can read that one note until a day after it. A manager sees that an hour was booked, never what was written about it.

Go, Postgres, JSON over HTTPS. The app is its only client.

**Status:** built for a first pilot with one trainer and a few clients. It is not hosted yet.

## Run it

You need the Go version in [go.mod](go.mod) and Docker.

```bash
cp .env.example .env
make start
set -a; source .env; set +a
make migrate
go run ./cmd/api
```

`make start` runs Postgres in Docker. The third line is needed because the API reads the environment, not the `.env` file.

In another terminal, check that the API answers and reaches the database:

```bash
curl http://localhost:8080/ready
```

Every route is described at [localhost:8080/docs/index.html](http://localhost:8080/docs/index.html), in development only. `make stop` stops Postgres and keeps its data in `data/postgres`.

## What it covers

| Area | What the API does |
| --- | --- |
| Account | Register, sign in, renew, reset a password, ask for deletion |
| Joining | A trainer's own workspace, client invites, center invites. An invite works once, for seven days |
| The week | Open and closed hours, requests, fixed weeks, moving and cancelling |
| Session log | The trainer writes it, the client reads it |
| Balance | Sessions left, corrections, and the cancel rule |
| Training | Solo days, the exercise library, progress, goal and limits |
| Center | Branches, people, the timetable, cover trainers, the weekly summary |
| Alerts | In-app updates and push |

## Rules every route keeps

- **Access comes from the membership.** The access token names the person and nothing else. A role, center or branch in a request body grants nothing.
- **The selected center and branch are headers.** `X-Weekset-Center` and `X-Weekset-Branch` are checked against the caller's memberships.
- **Hidden means 404.** Another center, another branch or another trainer's client is `not_found`. A suspended membership is 403 `membership_suspended`.
- **Notes stay private.** Managers and the center account get no note, sets, reps or load. Logs and the audit trail hold ids, not workout content or personal data.
- **Every timestamp is UTC.** Calendar dates follow the center's time zone.
- **Errors have one shape.** The app branches on `code`:

  ```json
  {"error": {"code": "not_found", "message": "not found"}}
  ```

An access token lasts 15 minutes. The refresh token changes on each use, and using an old one ends that session.

## Settings

[.env.example](.env.example) lists every variable. Never commit `.env`.

| Name | What it does |
| --- | --- |
| `APP_ENV` | `development` turns on `/docs` and relaxes the checks below. |
| `APP_PORT` | Default `8080`. |
| `DATABASE_URL` | Postgres. Without it only `/health` and `/ready` answer. |
| `JWT_SECRET` | Signs access tokens. Outside development it must be private and at least 32 characters. |
| `SMTP_HOST`, `SMTP_PORT`, `SMTP_USERNAME`, `SMTP_PASSWORD`, `MAIL_FROM` | Password reset email, always over TLS. Development sends nothing while `SMTP_HOST` is empty. |
| `INVITE_LINK_URL`, `RESET_LINK_URL` | The web pages that open the app from an invite or a reset email. Both can stay empty. |
| `FIREBASE_CREDENTIALS_FILE` | Path to the service account key, outside this repository. Without it no push is sent. |

## Release

A push to `main` tests the API and deploys it, once the deploy is turned on. [docs/deploy.md](docs/deploy.md) has the setup.

By hand:

1. Build the image: `docker build -t weekset-api .`
2. Run it with the argument `migrate`. It applies the migrations and stops.
3. Start the new version.

Serve it only behind TLS. The process itself speaks plain HTTP. Outside development it does not start without a valid `JWT_SECRET` and the mail settings.

Use `/health` to see that the process is up, and `/ready` to see that the database answers.

## Find your way around

Requests go one way, and SQL lives only in `internal/adapter/postgres`:

```text
cmd/api/              wiring and startup
internal/
  adapter/http/       routes, validation, API docs comments
  usecase/            what a request does
  port/               the interfaces between them
  domain/             the rules, without HTTP or SQL
  adapter/postgres/   the queries
  adapter/smtp, fcm/  email and push
migrations/           SQL, built into the binary
docs/                 code guidelines and generated API docs
```

| Read | For |
| --- | --- |
| [docs/code-guidelines.md](docs/code-guidelines.md) | How to write Go here: layers, logging, errors, tests |
| [AGENTS.md](AGENTS.md) | How to work in this repository, for people and coding assistants |
| [Weekset PRODUCT.md](https://github.com/vickydk/weekset/blob/main/PRODUCT.md) | Who Weekset serves and what is in scope |
| [Phase 2 decisions](https://github.com/vickydk/weekset/blob/main/docs/phase-2-decisions.md) | Why the product behaves as it does |

## Before a pull request

```bash
go fmt ./...
go vet ./...
go test ./...
```

These tests need no database. The Postgres tests do, and **they delete everything in the database they are given**. Use a separate one, never your development database:

```bash
docker compose exec postgres createdb -U weekset weekset_test
```

```bash
DATABASE_URL="postgres://weekset:weekset@localhost:5432/weekset_test?sslmode=disable" go test -tags integration ./internal/adapter/postgres
```

A changed route needs its docs in the same change. Run `make swagger`; a test fails when a route is missing. It needs `swag`:

```bash
go install github.com/swaggo/swag/cmd/swag@v1.16.6
```

## License

[MIT](LICENSE)
