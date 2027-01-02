# Installing without rmpp setup

rmpp setup does everything on this page for you. Use these steps if you prefer the command line on the Paper Pro, or
already use [Vellum](https://github.com/vellum-dev/vellum). They are the same for every rmpp add-on: only the
package names differ ([packages.md](packages.md)).

You need developer mode and SSH as root: [ssh.md](ssh.md).

## 1. Vellum

Skip this if `vellum` already runs on the Paper Pro. Otherwise install it as its
[README](https://github.com/vellum-dev/vellum-cli#installation) describes (two lines on the Paper Pro, which check
the download against a published hash). It ends with `Vellum installed successfully!`. Then reload the shell, or
`vellum` is not found:

```sh
exec bash --login
```

## 2. The rmpp package repository

On the Paper Pro, once:

```sh
wget -qO- https://lorancecall.github.io/rmpp-packages/install.sh | sh
```

It adds `https://lorancecall.github.io/rmpp-packages` to Vellum's repositories and its public signing key
(`lorancecall-rmpp.rsa.pub`) to Vellum's keys, then runs `vellum update`.

It worked when the last line starts with `Added https://lorancecall.github.io/rmpp-packages`. **Without that line it
failed, even if nothing is shown** (`wget -q` hides download errors): check that the Paper Pro is on Wi-Fi (the USB
connection alone gives it no internet) and run the command again. To see the error, leave out the `q`: `wget -O- ...`.

## 3. Add-ons

```sh
vellum add rmpp-bt                    # one add-on
vellum add rmpp-lang rmpp-lang-ko     # an add-on with a language
```

Each package installs what it depends on (`rmpp-preload` always): see [packages.md](packages.md). xochitl restarts
once, about 15 seconds after the command ends, also when several packages are installed together.

## Later

| When | Command |
|---|---|
| Updates | `vellum update && vellum upgrade` |
| After a reMarkable OS update | `vellum update && vellum upgrade`, then `vellum reenable` (puts the add-ons' system files back). `vellum add` refuses to run before the upgrade |
| Remove | see [uninstall.md](uninstall.md) |

`vellum update` failing with an untrusted signature means the Paper Pro lacks the current public key: run step 2 again.
Installed add-ons keep working in the meantime.
