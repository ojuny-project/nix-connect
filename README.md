# nix-connect

Auto-discovering LAN management utility for NixOS devices.

nix-connect discovers devices on a local network, manages them from a device that
holds a management key, and exposes SSH, device information, flake installation,
deploy-rs updates and flake registration. It ships a daemon, a CLI with a TUI
(`nixconnect`, alias `ncon`) and a GTK4 client.

Status: the daemon, CLI, TUI and GTK4 client, the install, deploy and update
flows, pairing, multi-key selection, rotation, key re-deploy, revocation, key
sharing, publish and the deploy target ISO are implemented. The local control
socket is restricted by group membership; per-UID authorization and the
service-user split are open. The governing design is
[docs/design.md](docs/design.md). The delivery plan is
[docs/implementation-plan.md](docs/implementation-plan.md).

## Components

- `nixconnect-daemon`: discovery, identity, pairing, registration and jobs.
- `nixconnect`: the CLI. Running it with no arguments opens the TUI.
- `nixconnect-gui`: the GTK4 client.
- `nixconnect-vpn`: the server-mode WireGuard VPN hub.
- `nixconnect-web`: the reduced server-mode webUI, integrated with home-server authentication.

The frontends are clients of the daemon and require it at runtime.

## Binaries

Each release publishes three self-extracting bundles and a small flake that
installs them without a source build:

- `nixconnect.bin`
- `nixconnect-daemon.bin`
- `nixconnect-gui.bin`

The bundles are published under
`https://github.com/ojuny-project/nix-connect/releases/download/<tag>/`. They
carry their full closure and run on a plain Linux system. `SHA256SUMS` is
published next to them.

The release flake is `nix-connect-flake.tar.gz` in the same release. Add it as
an input when the runtime should install the pinned asset instead of compiling:

```nix
{
  inputs.nix-connect-bin.url =
    "tarball+https://github.com/ojuny-project/nix-connect/releases/download/v0.1.0/nix-connect-flake.tar.gz";
}
```

Use the packages in a system configuration:

```nix
{ inputs, pkgs, ... }:
{
  environment.systemPackages = [
    inputs.nix-connect-bin.packages.${pkgs.system}.nixconnect
    inputs.nix-connect-bin.packages.${pkgs.system}.nixconnect-daemon
    inputs.nix-connect-bin.packages.${pkgs.system}.nixconnect-gui
  ];
}
```

The release flake installs the exact uploaded asset and pins its hash. It does
not replace the source flake for the NixOS module, the deploytarget ISO or the
development build.

Run the CLI without installing:

```console
$ nix run github:ojuny-project/nix-connect#nixconnect
```

## Development

```console
$ nix develop
$ go test ./...
$ go build ./...
$ go vet ./...
```

The devshell contains Go, gcc, pkg-config, GTK4, libadwaita, git, openssh,
pamtester, deploy-rs, disko and nixos-anywhere. The devshell toolchain is Go
1.27.3 on x86_64-linux.

Verification:

```console
$ nix develop --command go test ./...
$ nix develop --command go vet ./...
$ nix flake check
$ nix build .#checks.x86_64-linux.single-node
$ nix build .#checks.x86_64-linux.two-node
$ nix build .#nixosConfigurations.deploytarget.config.system.build.isoImage
```

Run the daemon against a temporary state directory:

```console
$ nix develop --command go run ./cmd/nixconnect-daemon \
    --state-dir /tmp/nix-connect-state \
    --socket /tmp/nix-connect.sock \
    --agent-socket /tmp/nix-connect-agent.sock
```

Run the CLI against that socket:

```console
$ nix develop --command go run ./cmd/nixconnect --socket /tmp/nix-connect.sock
```

## NixOS

```nix
{
  inputs.nix-connect.url = "github:ojuny-project/nix-connect";

  outputs = inputs@{ nixpkgs, ... }: {
    nixosConfigurations.host = nixpkgs.lib.nixosSystem {
      system = "x86_64-linux";
      modules = [
        inputs.nix-connect.nixosModules.default
        {
          services.nix-connect = {
            enable = true;
            discovery.auto = true;
          };
        }
      ];
    };
  };
}
```

The module creates the service, the state and runtime directories, the
`nix-connect` group, the local PAM service and the firewall entries.

## Deploy target ISO

```console
$ nix build .#nixosConfigurations.deploytarget.config.system.build.isoImage
```

The daemon builds the same image as a job:

```console
$ nixconnect build-iso
```

The runtime form embeds the selected management public key. It builds the ISO from
a git flake template URL stored on the device, defaulting to
`github:ojuny-project/nix-connect` and exposing
`nixosConfigurations.deploytarget`. The source can be changed from the GUI, the
TUI, or `build-iso --source URL` without rebuilding the daemon. The daemon writes
a wrapper flake that extends that target with the current selected key, then
builds the ISO as a Nix out-link. The template revision is independent of the
daemon revision. The default out-link is `deploy-target-iso` in the current
directory; `--output PATH`
or `-o PATH` overrides it, and `~` in `PATH` expands to the caller's home
directory. The out-link points to the Nix result directory, so the image is at
`deploy-target-iso/iso/deploytarget-<short-id>.iso`. The out-link and every
directory the daemon creates for it belong to the invoking user. The daemon does
not copy the image. The direct expression builds the generic image used by CI.

The image boots to a console, connects wired networking with DHCP and starts the
daemon. On Wi-Fi, run `nmtui` from the console. The module option
`adminAuthorizedKey` seeds the management public key at build time, and
`adminAuthorizedKeyFile` names the file sshd and the daemon share.

When a deploy starts, the live target switches to tty2 and opens a full-screen
monitor. It shows the phase, a progress bar, the elapsed time and the result.
Press Escape to return to the tty1 console. The monitor shows Ojuny marks only
when the deployed flake is an Ojuny template; any other flake gets a neutral
"System deployment" title.

## Ojuny install options

A live Ojuny install can use a second drive as `/home`:

```console
$ nixconnect deploy <device> --flake URL --host <host> \
    --home-mode reformat --home-disk /dev/sdb --home-filesystem ext4
$ nixconnect deploy <device> --flake URL --host <host> \
    --home-mode reformat --home-disk /dev/sdb --home-filesystem btrfs \
    --home-encrypt --home-passphrase 'secret'
$ nixconnect deploy <device> --flake URL --host <host> \
    --home-mode existing --home-partition /dev/sdb1
```

`--home-mode` accepts `none`, `reformat` and `existing`. `reformat` requires a
whole disk, creates one GPT partition and formats it as ext4, btrfs, xfs or
f2fs. `existing` mounts an ext4, btrfs, xfs or f2fs partition—or an existing
`crypto_LUKS` partition—without formatting it. Both modes reject the target disk,
the live medium, mounted devices, removable and USB media, the ESP and
unsupported filesystems. The same fields are available in the GTK wizard and
the TUI deploy form.

LUKS is optional for both modes. For `reformat`, enable `--home-encrypt` and
provide `--home-passphrase`, unless root encryption is enabled with `--encrypt`
and `--disk-passphrase`: then the root passphrase is reused and no separate home
passphrase is required. For `existing`, a plain supported partition mounts
directly, while a `crypto_LUKS` partition is opened as `crypthome`. An existing
LUKS partition uses `--home-passphrase` when provided, or the root passphrase
when `--home-passphrase` is omitted and root encryption is enabled. If both
passphrases are set and differ, the home passphrase opens the partition and the
root passphrase is added as an additional key using a temporary mode-0600 key
file that is deleted immediately. The boot passphrase is prompted by initrd at
boot; no persistent keyfile is written.

The GTK wizard shows the home controls on a separate Home drive page after Disk
format and hides controls that do not apply to the selected home mode. The TUI
deploy form skips the same irrelevant rows. Both exclude the currently selected
root disk, including a manually entered root device path, from the home disk
choices. The summary shows the encryption mode without exposing passphrases.

The home device is mounted before `regenerate-hardware`, so the generated
hardware module contains `fileSystems."/home"`. The primary user's directory is
normalized to mode `0700` and ownership `1000:100`, the home mount is unmounted
and the LUKS mapper is closed after the install. The generic non-Ojuny flake
install path is unchanged.

## Template pre-seed

A template may expose an optional `seed-home` flake application to pre-seed
state in the installed home. After the prepared flake is staged into the target
home and its git state is set up, nix-connect runs:

```console
$ nix run path:<source>#seed-home -- \
    --home <installer target home> \
    --flake-path /home/<user>/<clone-path> \
    --username <user> --hostname <host> --shell <shell>
```

Templates that omit `seed-home` are left untouched. Templates own their
pre-seed payloads, including the `nix-settings-gui` configuration; nix-connect
does not write any fallback GUI configuration. The target home ownership is
normalized to `1000:100` after seeding.

## Branch selection

One fork can serve several devices: keep one branch per device in the same
repository and select the branch for each deployment. The registration stores
that branch and every later update uses it.

The GTK deploy wizard shows the remote branch names below the branch field. The
field stays editable, so a branch that is not listed can still be typed. The
list refreshes when the flake URL changes, and a failed listing only leaves the
list empty; the wizard keeps working with the typed branch.

`nixconnect branches --flake URL` prints the same remote branch names one per
line.

The branch is part of the registration and of every deploy and publish request:

```console
$ nixconnect register <device> --flake URL --branch <device-branch> --host <host>
$ nixconnect deploy <device> --flake URL --branch <device-branch> --host <host>
$ nixconnect publish --remote URL --branch <device-branch>
```

`--branch` defaults to `main` on `register` and `deploy`. On `publish` an empty
`--branch` keeps the registered branch, falling back to `main`. The branch list
is advisory and does not change the existing flag behavior or the install flow.

Device self-registration with `services.nix-connect.registration.branch = ""`
resolves the checked-out branch of the local repository at runtime. Set an
explicit branch to pin it instead.

## Managed flake status

Managed devices report the registered flake URL and branch, the local flake
checkout path, the local checkout's upstream URL and branch, and the
ahead/behind comparison between the local checkout and the registered branch.
When the two histories share no commit, the comparison reports `non-related`.

`nixconnect flake <device>` prints the fields as text; `--json` prints the
status object. The TUI device detail view and the GUI selected-device panel show
the same information. The comparison reads the local checkout and fetches the
two revisions into a temporary git repository, so it does not modify the
checkout.

The target local path is recorded by Ojuny and generic installs and by publish.
Existing registrations fall back to the path in a local-path repository or
`/home/<account>/repos/nix-flake`. `services.nix-connect.registration.localPath`
seeds an explicit path on first start.

## Push to local upstream

When a managed device's local flake has a configured upstream branch, it can push
the checked-out commits to that upstream. The action is available only when the
flake status reports a configured upstream; uncommitted files are not committed
or pushed.

`nixconnect push <device>` runs the push as a target job. The TUI uses `U` and
the GUI has a `Push changes` action, both of which prompt for the target sudo
password when the consent gate needs one. The target pushes `HEAD` to the
upstream branch, verifies the remote head matches the local commit, and logs the
result. The push uses the target's local git configuration and credentials;
nix-connect does not manage them.

## Update from the local flake

When the target's local checkout has a configured upstream whose repository and
branch match the registration, update fast-forward pulls that checkout and
builds the new system from the local path. The registration keeps the remote
repository and branch. If the local checkout or upstream does not match, update
keeps the existing remote build path. A pull that cannot fast-forward stops the
update before building or activating.

## nix-web-gui

When the nix-connect NixOS module is evaluated with `services.nix-web-gui`
present, it reads `services.nix-web-gui.enable` and
`services.nix-web-gui.port`, falling back to disabled and `8787`, and passes
them to the daemon. The daemon signs `web-gui` and `web-gui-port` into the
public info payload, so discovery carries them to the administration device.

The GTK client shows an `Open nix-web-gui` button in the selected-device status
panel when the device advertises nix-web-gui. The button opens
`http://<targetip>:<targetport>` in the user's browser through `xdg-open`, with
`gio open` as a fallback.

## nix-settings-gui remote settings

The GTK client shows an `Open remote settings` button in the selected-device
status panel. The button is available only when `nix-settings-gui` is installed
locally and the selected device has a readable registration with a repository
and branch. When unavailable it is disabled and its tooltip lists every missing
requirement.

Activating it prepares `~/repos/remote/<hostname>-<shortID>` from the selected
device's registration: it clones when absent, discards local uncommitted,
untracked and unpushed changes and syncs to the remote branch when the origin
URL and branch match, and replaces the checkout when the URL or branch differs.
If the selected device's local flake is ahead of its matching upstream, the
device first runs a push job and waits for it before the local checkout pulls,
prompting for the target sudo password when the consent gate needs one. It then
starts `nix-settings-gui --remote <path>`. Remote settings windows open
that checkout in remote mode, use `nix-settings-gui`'s `Save & pre-build` action
for `nixos-rebuild build --flake`, and leave the normal nix-settings-gui flake
path unchanged.

## Documentation

- [Design](docs/design.md)
- [Server mode design](docs/server-mode.md)
- [Implementation plan](docs/implementation-plan.md)

## License

GPL-3.0-only. See [LICENSE](LICENSE).
