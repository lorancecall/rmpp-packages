# rmpp setup: the installer

rmpp setup is the desktop app (Windows, macOS, Linux) and the same steps as a script (`install-rmpp.sh`,
`install-rmpp.ps1`): see the [README](../README.md#install) to get it. It logs in with the root password once, sets
up an SSH key, installs Vellum if it is missing, adds the rmpp package repository and installs the add-ons you pick.

## The menu

One line per mod (short description, "installed" mark), and the full description of the mod under the cursor below
the list. Languages (with Korean) and Bluetooth are selected by default; installed mods stay selected. Picking
handwriting recognition also picks its Korean model: change it to the languages you write. Script keys:
↑↓ to move, Space to select, **L to switch between Korean and English** (the language starts from your system
language), Enter to install, Q to quit (nothing is installed).

What each entry installs, including the packages that come with it: [packages.md](packages.md).

The menu is built from a catalog ([`mods.txt`](../mods.txt) plus an `rmpp-mod.conf` in each mod's repository). A new
mod is found by its repository's topic `rmpp`, with no change here: see [MODS.md](../MODS.md).

## Buttons (desktop app)

| Button | What it does |
|---|---|
| **Install ticked** | installs the ticked mods that are not installed yet |
| **Remove unticked installed** | removes the installed mods you unticked ([uninstall.md](uninstall.md#1-one-add-on)) |
| **Restore** | after a reMarkable OS update: puts the add-ons' system files back (`vellum reenable`) |
| **Remove everything** | every rmpp add-on and system file ([uninstall.md](uninstall.md#2-everything)) |
| **Clean up leftover system files** | after a factory reset ([uninstall.md](uninstall.md#before-a-factory-reset-or-handing-the-paper-pro-on)) |

## Script options

Windows: add them after `-File install-rmpp.ps1`, with `powershell` or `pwsh`.

| | Linux / macOS | Windows |
|---|---|---|
| Paper Pro address | `sh install-rmpp.sh 10.11.99.1` | `-TabletHost 10.11.99.1` |
| pick mods, no menu | `--packages rmpp-bt,rmpp-tailscale` | `-Packages rmpp-bt,rmpp-tailscale` |
| default selection, no questions | `--yes` | `-Yes` |
| language | `--lang ko` or `--lang en` | `-Lang ko` or `-Lang en` |
| remove everything | `--uninstall` (add `--purge`, `--vellum`) | `-Uninstall` (add `-Purge`, `-Vellum`) |

Without rmpp setup: [manual-install.md](manual-install.md).

## After a reMarkable OS update

An OS update replaces the system files the add-ons live in, and Vellum installs nothing new until `vellum upgrade` has
matched the installed packages to the new OS version.

- **Script:** run it again. It runs `vellum upgrade` (this updates every installed Vellum package, other
  repositories' too), then `vellum reenable`, then installs what you picked. It stops before restoring if an installed
  package has no version for the new OS yet; Vellum's message names it.
- **App:** **Restore** runs `vellum reenable` only. Before you install something new with the app, run
  `vellum upgrade` once on the Paper Pro ([ssh.md](ssh.md)).

If SSH does not connect right after the restore, restart the Paper Pro: Vellum remounts `/etc` while it restores, and
the SSH host key can be missing until the next boot.
