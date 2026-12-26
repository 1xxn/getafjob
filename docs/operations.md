# Operator handbook

For the person who runs an instance. The command `getafjob` on the server comes from [deploy/install.sh](../deploy/install.sh); it knows the settings in `/etc/getafjob/getafjob.env`. For staging write `getafjob --staging ...`.

## Every day, two minutes

```bash
getafjob status
```

It lists the services, whether applications go out, the age of every kind of backup, what the last restore for a test brought back, and the open alerts. It ends with 1 when something needs you. Alerts come by mail, too: [Alerts](#alerts).

The console at `/admin` answers the same questions in the browser, and those about customers: the first page says what needs you, each place below it answers one question. It opens with a passkey only; the first owner sets it up there. Give colleagues who answer customers the role support: they see customers, applications and messages, but neither money nor settings. Everything anybody does is in the log, also the commands on the server.

## Every week

- `getafjob update` puts the newest release into service. Read its notes first.
- `apt-get update && apt-get upgrade` for the server, and a restart when it asks for one. The services stop cleanly and come back by themselves.
- Look at the disk: `df -h /`. Below 20 % free, `docker image prune -a` removes the images of old versions. Keep the last one: a rollback needs it.

## Updates

What `getafjob update` does, and what users see of it:

1. It pulls the images, checks their signatures and tries the settings with the new version. Until here nothing was touched.
2. It saves the latest changes of the database and updates its tables. The old version keeps running meanwhile.
3. It stops the runners: a form that is being sent is finished, the others are set aside with what is filled in and go on later.
4. It replaces `serve`. Requests wait for it, up to 20 seconds; after that visitors see "Back in a moment", a page that loads again on its own.
5. When the new version does not get healthy within three minutes, the old one comes back by itself. The last lines of the log are in `/var/lib/getafjob/deploy/getafjob.failed.log`.

`getafjob rollback` goes back by hand. The tables stay as they are: a migration only adds, and what an old version uses is removed one release later. Whoever writes a migration has to keep to that.

## Backup

The service `backup` makes them on its own, encrypted before they leave the server:

| Kind | When | Kept | What for |
|---|---|---|---|
| base, wal | copy of the cluster at 2:30, the log of changes every 5 minutes | 7 days | the way back after a loss, up to the last minutes or to any moment |
| dump | 2:30 | 7 days, then one a week for 5 weeks | an older day, or another major of Postgres |
| keys | hourly | 7 days | the keys that open what accounts have sealed. They are not in the dump |
| files | hourly | 7 days, then one a week for 5 weeks | documents, pictures, mails |
| check | after the copy | | restores base with wal, and the dump, into empty clusters, reads every table and 5 % of the repository |

After an account is deleted, its key is in no backup any more a week later, and its row in none after five weeks. The privacy policy names both times; whoever changes them (`keep` in `internal/backup/backup.go`) has to change the text.

**Keep `master_key` and `backup_password` from `/etc/getafjob/secrets` in another place.** Without the second no backup can be opened, without the first nobody can read what is in it.

The place for backups is `GETAFJOB_BACKUP_REPOSITORY`: S3 (`s3:https://host/bucket`), SSH (`sftp://user@host:port/path`) or a server for restic (`rest:https://host/path`). A thief on the server could delete the backups with these keys. Against that, switch on versions or object lock for the bucket, or snapshots of the storage box.

```bash
getafjob backup          # now
getafjob backup list     # what there is
getafjob backup check    # restore it for a test
```

## Restore

```bash
getafjob restore                                    # everything up to the last saved change
getafjob restore --to 2026-12-24T18:30:00+01:00     # the state at a moment of the last seven days
getafjob restore --dump latest                      # a dump (its ID from "backup list")
```

On a new server: install the same version with `deploy/install.sh`, naming the same place for backups. Stop when it has written `/etc/getafjob`, put the saved `master_key` and `backup_password` in the place of the new ones, and run the restore. The first backup of the new server must not run before that.

After a restore nothing is sent. What was due when the old system stopped may have gone out in the minutes that were lost, so those applications are marked as unclear and their users are asked. Tell the restore when the old system stopped (`--down-since`), or everything that came due since then is asked about. Have a look at the site, then:

```bash
getafjob sending release
```

The old cluster stays in the volume as `docker-before-<time>`. Remove it when all is well.

## When something is broken

| You see | Do |
|---|---|
| The site is down | `getafjob status`. A service that restarts: `getafjob logs serve`. All are healthy: `getafjob logs caddy`, then DNS and the certificate. After an update: `getafjob rollback` |
| "Applications are planned, but none went out" | `getafjob logs runner`. Browsers do not start: memory, or AppArmor ([deployment.md](deployment.md#apparmor-on-ubuntu)) |
| Something wrong is being sent | `getafjob sending hold` stops all applications at once, the site stays open. `getafjob sending release` ends it. Both are in the console, too, under Operation |
| Mails do not go out | `getafjob logs worker`, then the page of your mail provider. Password changed: write it into `smtp_url`, `getafjob compose up -d --force-recreate serve worker` |
| The disk is full | `docker system df`. Postgres keeps up to 8 GB of its log when the backup stands still: look at `getafjob logs backup` |
| Backups fail | The reason is in `getafjob status`. Never make a new repository in the place of the old one before you know why |
| Somebody got in | [Data breach](privacy-records.md#data-breach): hold the sending, keep the logs, change the keys below |

## Keys

| Key | Change it |
|---|---|
| `master_key` | [deployment.md](deployment.md#master-key-rotation). Backups of the last week need the old one: keep it for eight days |
| `backup_password` | `getafjob compose exec backup restic key add` with the new one, write it into the file, recreate `backup`, then `restic key remove` the old one |
| `db_*_password` | Write a new value into the file. Owner (`db_password`): first `ALTER ROLE getafjob PASSWORD '...'` in the database. Then `getafjob compose up -d --force-recreate` |
| `runner_secret`, `reader_secret` | Write a new value into the file, then `getafjob compose up -d --force-recreate serve worker runner reader` |
| `smtp_url`, Stripe, Google | Make a new one at the provider, write it into the file, recreate `serve` and `worker`, delete the old one there |
| `DEVICE_SIGN_KEY` (secret of the GitHub environment `release`) | Signs the updates of the program for the own computer. `go run ./internal/device/sign key` makes a pair: the secret line becomes the GitHub secret, with a copy offline, the public one goes into `internal/device/update.pub`. As long as that file is empty, no program updates itself. Programs in use trust only the key they were built with: release once with the new public key, signed with the old key, then change the secret |

`getafjob admin gen-secret` prints a new value. The directory belongs to root alone (0700); the files in it are readable (0444), because the services do not run as root.

## Alerts

Prometheus and Alertmanager are on in production (about 100 MB of memory together with the collector). The rules are in [alerts.yaml](../deploy/observability/alerts.yaml), the address for the mails in `/etc/getafjob/alertmanager.yaml`. Dashboards, traces and logs need more memory and start with the profile `observability` and `GETAFJOB_OTEL_CONFIG=config.yaml`; look at them through an SSH tunnel to `127.0.0.1:3000`.

A server that is off cannot send alerts. The status page looks from outside.

## Status page

It is on GitHub Pages, away from the server, and costs nothing:

1. In the repository on GitHub: Settings, Pages, Source "GitHub Actions".
2. Settings, Secrets and variables, Actions, Variables: `GETAFJOB_STATUS_URL` with the address of the site.
3. Actions, Status page, Run workflow.

Every ten minutes the workflow opens the site and writes the page. After two failed checks in a row its run fails, and GitHub mails you. To say something, also when the server is off, open an issue with the label `incident`: title and text show on the page until you close it, and two weeks more as solved. Only issues of people who run the repository count. GitHub starts such workflows late at busy times, and stops them after 60 days without a commit in the repository; it writes a mail before.

## How many people at the same time

Measured on 2026-12-26 with two cores each for `serve` and PostgreSQL, live events open, a new page every 10 seconds, one
account with 2,500 rated jobs for everybody:

| People at the same time | Half of the pages within | 95 % within | Failed |
|---|---|---|---|
| 100 | 15 ms | 22 ms | 0 of 402 |
| 1,000 | 15 ms | 23 ms | 0 of 4,009 |

Everybody used the same account, so the database had less to read than with a thousand different ones. Repeat it with
`getafjob admin load-test -email … -users 1000 -think 10s -duration 40s -stream`. How many applications go out depends on the
application systems and the runners instead, see the operation page of the console.
