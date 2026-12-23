# Deploy

Every pull request is built, vetted, format-checked and tested, with and without Postgres. A push to `main` runs the same checks and then deploys to a Lightsail server over SSH: it builds the image there, applies the migrations, and starts the new version behind Caddy, which gets the TLS certificate.

**The deploy is off** until the repository variable `DEPLOY_ENABLED` is `true`.

## Set up the server once

You need a server of its own with Docker, Docker Compose and Git, ports 80 and 443 open, and a domain that points to it. Another service that already uses those ports, such as a second Caddy, stops this one from starting.

1. Get the code into the folder the deploy uses:

   ```bash
   git clone https://github.com/vickydk/weekset-api.git ~/weekset-api
   ```

2. Write `~/weekset-api/.env`. It is ignored by Git, and a deploy keeps it.

   | Name | Value |
   | --- | --- |
   | `API_DOMAIN` | The domain, without `https://` |
   | `POSTGRES_PASSWORD` | From `openssl rand -hex 24`. Letters and digits only, because it is part of an address. Postgres reads it only on the first start. |
   | `JWT_SECRET` | From `openssl rand -hex 32` |
   | `SMTP_HOST`, `MAIL_FROM` | Required, the API does not start without them |
   | `SMTP_PORT`, `SMTP_USERNAME`, `SMTP_PASSWORD` | From the email provider. The port is 587 when empty. |
   | `INVITE_LINK_URL`, `RESET_LINK_URL` | Optional |
   | `FIREBASE_CREDENTIALS_FILE` | Optional. Put the key in `~/weekset-api/secrets/`, readable by every user, and set `/run/secrets/<file name>`. |

3. In the GitHub repository, add the secrets `LIGHTSAIL_HOST`, `LIGHTSAIL_USER` and `LIGHTSAIL_SSH_KEY`, then the variable `DEPLOY_ENABLED` with the value `true`.
4. Run the **CI/CD** workflow on `main` from the Actions tab.

## When a deploy fails

- The migrations run before the new version starts. If one fails, the old version keeps running.
- Migrations only go forward. Going back to an older version means reverting the commit, so a migration must keep the previous version working.

This setup makes no backups of the database.
