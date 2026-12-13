# Try it on your Mac

`tiffin try` runs a full Tiffin box on your own computer and deploys a starter site to it.
It needs no account, no card and no server. Use it to see what a box does before you rent
one, then move the project to a server when it is ready.

Install `minisign` first (`brew install minisign` on macOS or your Linux package manager). [Inspect the installer](https://shiptiffin.com/install.sh) and compare its public key with [the release keys](https://github.com/shiptiffin/tiffin/blob/main/internal/release/keys.go) from a trusted checkout. The installer requires a valid signature and matching SHA-256.

```bash
curl -fsSL https://shiptiffin.com/install.sh | sh
tiffin try
```

The first run takes about four minutes, most of it downloading Ubuntu. Later runs take
seconds.

## What it does

1. Installs [Lima](https://lima-vm.io), the tool that runs Linux VMs on a Mac, if it is
   missing. It asks first and uses Homebrew. `tiffin try --yes` skips the question.
2. Starts a box in a Lima VM: Ubuntu 26.04 with 2 vCPUs, 4 GB of memory and a data disk.
   This is the same software a server runs, with Postgres, KV, files, sign-in, jobs and
   backups on it.
3. Makes a starter site in `./hello-tiffin` and deploys it. `tiffin try my-site` picks
   another folder and project name.
4. Trusts the box's certificate, so browsers open its pages without a warning. macOS asks
   for your password or Touch ID for this, because it adds a certificate to your login
   keychain. Say no and everything still works, with a browser warning.
5. Opens the dashboard, signed in.

When it finishes it prints three things:

| | |
|---|---|
| App | `https://hello-tiffin.tiffin.localhost:8443` |
| Dashboard | `https://dashboard.tiffin.localhost:8443` |
| Files | the project's folder on your computer |

Run `tiffin try` again any time. It reuses the box and the project.

## Work on the project

The folder is an ordinary Tiffin project. Change a file, then:

```bash
cd hello-tiffin
tiffin deploy
```

To add a database, sign-in or a second app, edit `tiffin.config.ts`, run `tiffin plan`,
then `tiffin apply --confirm <hash>`. [Apps and deploys](https://shiptiffin.com/docs/apps.md) and the service guides
apply to the local box as they do to a server.

To connect an agent, create a project key in **Settings → API keys** and copy its connection command. Start with read and plan. Run `tiffin try` in your own terminal.

## What the local box can't do

- **Nobody else can reach it.** Its addresses end in `.localhost` and work on your
  computer only.
- **No custom domains and no public certificates.** Those need a server with a public
  address.
- **The VM is stopped after your Mac restarts.** `tiffin try` starts it again.
- **Linux and Windows.** On Linux, install Lima yourself first, then run `tiffin try`. On
  Windows, use a server.

## Move the project to a server

Make a box on a server, then move the project. Its code, database, files, secrets and
History go with it.

With ShipTiffin looking after the server ([managed](https://shiptiffin.com/docs/managed.md), $19 a month): choose a
name and pay at [shiptiffin.com/start](https://shiptiffin.com/start), then run the command
the page shows and move the project.

```bash
tiffin go-live root@YOUR_SERVER_IP --name shop --code <code>
tiffin projects move hello-tiffin --from local --to shop
```

On your own, for free, on any Ubuntu 26.04 or 24.04 server:

```bash
tiffin up --provider ssh --name shop --host root@YOUR_SERVER_IP
tiffin projects move hello-tiffin --from local --to shop
```

`--from local` matters: making the new box makes it the current one, and a move starts
from the current box unless you name another. More in [copying and moving](https://shiptiffin.com/docs/moving.md).

## Remove it

```bash
tiffin down --confirm local
```

This deletes the VM and its data disk, with every project on it. The project's folder on
your computer stays. The box's certificate stays in your login keychain until you delete
"Tiffin Local CA" in Keychain Access.
