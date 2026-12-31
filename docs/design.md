# nix-connect design

Status: implemented for LAN mode. Server mode is proposed in
[docs/server-mode.md](server-mode.md) and is not implemented. Section 24 lists
the binding limitations and docs/implementation-plan.md tracks the remaining
work.

This document is the governing design. Code, tests and user documentation follow
it. A change that contradicts a limitation in section 24 is rejected unless this
document is changed first.

## 1. Purpose

nix-connect is a LAN management utility for NixOS devices. Every device runs a
daemon that advertises itself, pairs with administration devices, and exposes
privileged operations: SSH access, device information, full installation of a
flake, deploy-rs updates, and flake registration. A CLI with a TUI and a
graphical client offer the same operations.

An optional server mode, specified in [docs/server-mode.md](server-mode.md), lets
one owner manage their own devices while away from home. It hosts a private
management VPN LAN and a reduced webUI integrated into home-server.

It works with generic flakes and with Ojuny templates. Ojuny templates get the
generated hardware, disko and user modules that the Ojuny installer flow
produces.

## 2. Goals

1. Discover devices on the LAN without configuration.
2. Show the same device list and the same actions in the CLI/TUI and the GUI.
3. Require no manual SSH setup on a target provisioned by nix-connect.
4. Use one administration SSH keypair across administration devices, shared
   securely over the LAN.
5. Support headless devices, including a server with only the daemon.
6. Install a flake to a live-boot target and carry the device identity and
   registration through the install.
7. Update an installed target with deploy-rs from a registered remote flake.
8. Let a target own a deployment job so the admin device does not need to hold a
   session for the install.
9. Support generic flakes and Ojuny templates with the same action surface.
10. Generate a deploytarget ISO that appears in nix-connect with no interaction
    on wired networking.
11. Publish a device's prepared flake to a new remote so a pre-installed device
    can be linked to its owner's repository.
12. Provide an optional single-owner server mode that hosts a private
    nix-connect VPN LAN and reduced webUI for the owner's own home devices.

## 3. Non-goals

1. Fleet management, a controller, users, groups or policy.
2. Direct public internet or WAN management outside the private server-mode VPN
   LAN, or cloud operation. The server-mode VPN is a private management LAN, not
   a general WAN or internet gateway.
3. Windows and macOS targets.
4. Private repositories, GitHub authentication or a credential store.
5. The handover feature for system integrators.
6. kexec installs and destructive reinstall of an installed device.
7. Secure Boot signing or provisioning of the deploytarget ISO.
8. Per-device administration SSH keys.
9. A binary cache or remote build offload. nix-cache-discovery and
   nix-builder-discovery keep their roles.
10. Editing or extending nix-settings-gui to fit a module shape.
11. Multi-tenant use, multi-group fleet operation or managing another owner's
    devices. Server mode is single-owner, single-key and single-group; its
    reduced webUI is specified in `docs/server-mode.md`.
12. Editing the user's flake outside the preparation and publish flows.
13. Changes to the existing Ojuny `remote-install` and `remote-setup` scripts.
    They stay as they are until nix-connect is validated.

## 4. Requirements

### 4.1 Runtime

- NixOS with flakes and a running nix-daemon on every participating device.
- A LAN where the discovery and control ports are reachable between devices.
- One TCP port pair per mesh. All devices in a mesh use the same ports.
- systemd on every device.
- x86_64-linux for the deploytarget ISO.
- Go for the daemon and both frontends.
- GTK4 for the graphical client.
- A live target needs enough memory for the live environment and a target disk
  larger than 8 GiB.
- Server mode adds the requirements in `docs/server-mode.md`: a server node that
  is an administration device with its selected management key, WireGuard on
  participating devices, a configurable server UDP endpoint, a private IPv4
  overlay CIDR and the home-server webUI integration.

### 4.2 Git

- Every deployed flake is a git URL and a branch. Local paths are not a deploy
  source.
- The admin device must have push access to the repository when the Ojuny
  preparation path commits and pushes.
- Public repositories only.
- git runs as the invoking user with that user's normal environment. nix-connect
  does not manage, store or inspect credentials.
- Local flake status reads the checkout and compares revisions in a temporary git
  repository. It does not modify the user's checkout.
- Push runs git on the target with the target's local configuration and
  credentials. nix-connect does not manage them.

### 4.3 Target provisioning

- A target installed from the deploytarget ISO needs no interaction on the target
  itself when wired.
- A target on Wi-Fi needs `nmtui` to connect. Nothing else is required.
- The target disk is selected during the deployment flow from the block devices
  the live target reports. The administrator applies the Ojuny disk filters:
  reject removable or USB disks, read-only disks, disks smaller than 8 GiB, the
  live medium, mounted disks or disks with mounted partitions, and disks that
  contain an existing vfat partition. An explicit device bypasses the filters.
- Firmware defaults to automatic detection from `/sys/firmware/efi`, with an
  explicit override.
- The installation settings mirror the Ojuny installer settings: disk,
  firmware, hostname, account, password or SSH keys, locale, keymap, timezone,
  swap, encryption and encryption passphrase.
- The optional second-drive `/home` step is part of the same install request.
  `homeMode` is `none`, `reformat` or `existing`. `reformat` requires a whole
  disk, creates one GPT partition and formats it as ext4, btrfs, xfs or f2fs,
  optionally inside LUKS2. `existing` mounts an ext4, btrfs, xfs or f2fs
  partition without formatting it, or opens an existing `crypto_LUKS` partition
  and mounts its inner filesystem. Both modes reject the target disk, the live
  medium, mounted devices, removable and USB media, the ESP and unsupported
  filesystems. LUKS is optional for both modes: `homeEncrypt` and
  `homePassphrase` encrypt a reformat, and an existing LUKS partition uses the
  home passphrase or the root passphrase. When root encryption is enabled
  (`Encrypt` and `DiskPassphrase`), an encrypted reformat reuses the root
  passphrase; an existing LUKS partition opened with a differing home passphrase
  gets the root passphrase added as an additional key via a temporary mode-0600
  key file deleted immediately. The boot passphrase is prompted by initrd; no
  persistent keyfile is written. The home device is mounted at `<root>/home`
  before `regenerate-hardware`, so the generated module records
  `fileSystems."/home"`.
- The GTK wizard places the home controls on a separate Home drive page after
  Disk format. The page shows only the controls for the selected mode: none hides
  all home drive controls, reformat shows disk, filesystem and optional
  encryption/passphrase, and existing shows the partition picker and LUKS
  passphrase when needed. The home disk choices exclude the currently selected
  root disk, including a manually entered root device path. The TUI deploy form
  applies the same conditional visibility and choice filtering, skipping hidden
  rows during navigation.
- Templates own home pre-seed state through an optional flake application
  `seed-home`, called as `nix run path:<source>#seed-home -- --home <target
  home> --flake-path /home/<user>/<clone-path> --username <user> --hostname
  <host> --shell <shell>` after the prepared tree is staged into the target home
  and before final home ownership normalization. A template without `seed-home`
  is a no-op. nix-connect writes no fallback `nix-settings-gui` configuration;
  templates that need one seed it from their own `seed-home`.

### 4.4 Secure Boot

- The deploytarget ISO is unsigned and requires Secure Boot to be disabled.
- Secure Boot is a post-install flow, matching Ojuny.
- The physical access boundary for an ISO install is documented as: Secure Boot
  plus a UEFI setup password on a correctly configured machine.

### 4.5 Magic rollback

- Magic rollback is enabled by default for activation of an installed device.
- It requires an administration device to remain reachable for the confirmation
  window.
- The automatic health check validates the new control plane and an SSH login as
  the configured account.
- The module sets the default mode and timeouts. A job can override them.
- Magic rollback is automatically disabled when the installed configuration does
  not include the daemon.

## 5. What to avoid

These are binding. Do not implement around them.

1. Do not hold an SSH session for the duration of an install or activation. SSH
   is used for the closure copy and the handoff, not for the job.
2. Do not assume passwordless sudo. The consent gate decides per device.
3. Do not run a mutation as a privileged process without the consent gate.
4. Do not store passwords, passphrases, private keys or git credentials in the
   Nix store, the job record, the event stream or any log.
5. Do not put the registered flake URL, account names, logs or certificate
   identities on the public plane.
6. Do not implement git credential handling, private repository access or
   GitHub authentication.
7. Do not run kexec. A destructive reinstall requires booting the ISO.
8. Do not move a registration on an installed device until the new generation is
   active and verified. An install stages it before the wipe so it survives.
9. Do not clear the non-updatable flag except through nix-connect's own publish
   or an explicit re-registration that verifies the remote.
10. Do not force push, rewrite history, or resolve git conflicts automatically.
11. Do not modify the user's repository in no-commit mode.
12. Do not leave the target's identity or registration to be regenerated after
    an install.
13. Do not add a daemon-less mode. The frontends require the local daemon.
14. Do not implement handover in nix-connect.
15. Do not add a boot-time consent code to the deploytarget ISO.
16. Do not sanitize or police disk identifiers in the user's repository.
17. Do not modify `nix-settings-gui/src/scan.rs` to accept a module shape. Change
    the module shape instead.
18. Do not attach `@option` annotations to values inside a list, `lib.mkMerge`,
    `map`, `forEach` or `lib.optionalAttrs`. Use a plain attribute set or a
    direct `lib.mkIf`.
19. Do not remove the magic rollback canary before the new control plane and an
    SSH login as the configured account both succeed.
20. Do not enable magic rollback when the new configuration does not include the
    daemon.

## 6. Components

Three independently installable packages:

- `nixconnect-daemon`: the local service. Owns device identity, the
  administration SSH key, discovery, trust, registration, jobs and the
  deploytarget ISO build.
- `nixconnect`: the CLI. Running it with no arguments opens the TUI. A second
  symlink named `ncon` points at the same binary.
- `nixconnect-gui`: the graphical client, Go with GTK4.

The frontends are clients of the daemon and require it at runtime. A server may
install only the daemon. An administration laptop installs the daemon plus one
or both frontends. There is no daemon-less mode.

The daemon runs as a system service with state under `/var/lib/nix-connect`.
Target-side operations execute as root. Administration-side preparation, clone,
commit and push execute as the calling user. The local control socket identifies
the caller by UID. No credentials are stored by any component.

The TUI and GUI share one client package and one control API, so parity is a
property of the API rather than a maintenance promise. The only intentional
asymmetry is interactive SSH: the TUI suspends and execs the system ssh, and the
GUI launches a terminal emulator with the same parameters.

### 6.1 CLI surface

`ncon` with no arguments opens the TUI. The headless commands are:

- `ncon status`
- `ncon devices`
- `ncon info <device>`
- `ncon flake <device> [--json]`
- `ncon ssh [-c CMD] <device>`
- `ncon jobs [--json]`, `ncon job [--error] <job>`
- `ncon confirm <job>`, `ncon cancel <job>`
- `ncon deploy <device> --flake URL`
- `ncon update <device>`
- `ncon register <device> --flake URL`
- `ncon unregister <device>`
- `ncon publish --remote URL`
- `ncon push <device>`
- `ncon reset`
- `ncon build-iso [--source URL] [--output PATH]`
- `ncon pair start <device>`, `ncon pair pending`, `ncon pair confirm <device> <code>`
- `ncon targets`, `ncon targets remove <device>`
- `ncon managers`, `ncon managers remove <fingerprint>`
- `ncon key list`, `ncon key select <fingerprint>`, `ncon key rotate`
- `ncon key redeploy <device>...`
- `ncon key share`, `ncon key receive <device> <secret>`
- `ncon panic` (revoke all management privileges)

For an Ojuny live install, `deploy` also accepts `--home-mode none|reformat|existing`,
`--home-disk DISK` for reformat, `--home-partition PARTITION` for existing,
`--home-filesystem ext4|btrfs|xfs|f2fs`, and `--home-encrypt` with
`--home-passphrase PASSPHRASE` for an encrypted reformat or an existing LUKS
partition. `--home-passphrase` is optional when root encryption is enabled with
`--encrypt` and `--disk-passphrase`; the root passphrase is reused for a
reformat, or added as an additional key to an existing LUKS partition when a
different home passphrase opens it. The GTK wizard and the TUI deploy form expose
the same fields, list only eligible whole disks and supported or LUKS partitions,
and show the selection and encryption state on the summary page.

Every command has a GUI equivalent. Mutating commands require the consent gate,
and the non-interactive form requires `--yes` where a confirmation would
otherwise be shown.

### 6.2 GUI surface

The GUI is a GTK4 client over the same control API. The window has a header bar
with the local identity and daemon state, a device table with HOST, ID, ADDRESS,
KIND, STATE and STATUS columns, and a status panel that shows either the local
device or the selected device. A plain click selects one device; Ctrl+click marks
additional devices and actions run on the marked devices in list order. The
dashboard polls the daemon every two seconds and rebuilds only when something it
renders changed, so the focused row and selected text survive a refresh. The
device detail shows both the advertised job and the jobs whose target is that
device. The actions are grouped as Manage, Connect and System. Every action has a
tooltip and a keyboard accelerator. Jobs, trust, management keys and the
deploytarget ISO use dedicated dialogs. The jobs dialog aggregates local jobs,
jobs started here on other devices, and the managed devices' own jobs. It
preserves the selected job across refreshes and shows the phase, error and
confirmation deadline. The trust dialog shows pending pairings, accepted manager
keys and managed devices, preserves the selected row, and delays a refresh for
500 ms after a selection. The keys dialog lists every held management key and
allows select, rotate, share and receive. The ISO dialog accepts an output link
and explains that the link points to `iso/<image>.iso`.

The target's NixOS module reads `services.nix-web-gui.enable` and
`services.nix-web-gui.port`, falling back to disabled and `8787`, and passes
them to the daemon. The daemon signs `web-gui` and `web-gui-port` into the
public info payload. When a selected device advertises nix-web-gui, the status
panel shows an `Open nix-web-gui` button that opens
`http://<targetip>:<targetport>` in the user's browser through `xdg-open`, with
`gio open` as a fallback.

The status panel shows a `Flake` section for the selected managed or self
device. It shows the registered flake URL and branch, the local flake path, the
local checkout's upstream URL and branch, and the ahead/behind comparison with
the registered branch. When the registered and local histories share no commit,
the comparison reads `non-related`. The section refreshes on rescan and after
mutating actions. The GUI and TUI expose a push action for a device whose local
branch has a configured upstream; it pushes the checked-out commits to the
upstream branch and does not commit uncommitted files.

The status panel also shows an `Open remote settings` button for the selected
device. It is enabled only when `nix-settings-gui` is installed locally and the
device's registration has a repository and branch; otherwise it is disabled and
its tooltip names every missing requirement. The registration is read through
the existing target endpoint for the self device and managed peers and is not
added to the public discovery payload. The action prepares
`~/repos/remote/<hostname>-<shortID>` by cloning when absent, discarding local
uncommitted, untracked and unpushed changes and resetting to the fetched remote
branch when the origin URL and branch match, or replacing the checkout when
the URL or branch differs. If the selected device's local flake is ahead of its
matching upstream, it first runs a push job on that device and waits for it,
prompting for the sudo password when the consent gate needs one, then pulls on
the local system. It then launches
`nix-settings-gui --remote <checkout-path>`. The remote window mode is a
nix-settings-gui feature: it exposes `Save & pre-build` for
`nixos-rebuild build --flake`, keeps one window per canonical remote path, and
does not overwrite the normal nix-settings-gui flake path or recents.

## 7. Planes and ports

| Plane | Default | Transport | Authentication | Contents |
| --- | --- | --- | --- | --- |
| Public info | TCP 5060 | Plain HTTP | None, signed payload | Hostname, addresses, SSH port, device kind, pairing boolean, capabilities, nix-web-gui enabled flag and port, daemon version, job summary |
| Control | TCP 5061 | HTTPS | Pinned device certificate for transport, management key signature for authority | Device details, account, registration, actions, jobs, events, pairing, key sharing |
| Local control | Unix socket | HTTP over Unix socket | Peer UID and PID via `SO_PEERCRED`, socket group | Same API, plus local-only actions |

The ports are module options: `services.nix-connect.infoPort` and
`services.nix-connect.controlPort`.

Server mode adds a configurable WireGuard UDP port, a configurable VPN-only
directory port and the home-server webUI integration. The VPN port is the only
server-mode port intended to be reachable from outside the server LAN, through a
router port forward or public-host firewall rule. Details, including the
protocol-aware nix-connect traffic allowlist for SSH, remote control and remote
casting, are in `docs/server-mode.md`.

Firewall rules follow nix-builder-discovery: the ports are opened to private,
link-local and unique-local prefixes only. A public-IP gate disables discovery
on networks the user has not explicitly trusted. The info endpoint is public by
design. The control plane is gated by mTLS and trust. Server mode treats the
private VPN overlay as a management LAN; its firewall and forwarding rules allow
peer-to-peer overlay traffic only for the nix-connect traffic set.

The public payload is signed with the device identity key. The signature covers
every byte before the signature field. The timestamp is a replay hint with a
tolerance, never an authorization decision.

## 8. Identity, pairing and key sharing

### 8.1 Device identity

Each device generates an Ed25519 keypair at first start. The private key lives in
the state directory, owned by the service user, mode 0400. The public key is the
device identity. The fingerprint is SHA-256 of the raw public key, base32 without
padding, and the short ID is its first eight characters. The TLS certificate is
self-signed from the same key and is compared by key, not by name.

### 8.2 Management keys

The management group key is an Ed25519 SSH keypair. A device may hold several
management private keys. Each is stored under `<stateDir>/management/`, mode 0400,
named after the SHA-256 of its public key, and exposed only through the
ssh-agent socket served by the daemon. Private keys never appear on a command
line, in an environment variable, or in the Nix store.

One held key is selected. The selected key is the only key used for pairing and
for building the deploytarget ISO. Management does not depend on the selection:
a device manages every target whose accepted key list contains any public key
whose private key it holds.

A device never manages itself remotely with its own key. The device's own keys
are authorized for local SSH, and remote management requests signed with a key
whose private half the target also holds are rejected.

The accepted manager keys on a target live in `<stateDir>/admin_authorized_keys`.
The daemon rewrites that file from the trust store plus the target's own keys.
The NixOS module adds it to `services.openssh.authorizedKeysFiles`, so sshd reads
the same file the daemon owns. The module option `adminAuthorizedKey` seeds the
file on first start, and `adminAuthorizedKeyFile` names it.

Because the file is the only source of daemon-managed authorized keys, removing a
key from the trust store removes SSH access as well. There is no second,
daemon-managed key list that survives revoking all management privileges. That
action also removes the removed manager lines from
`/etc/ssh/authorized_keys.d/<account>`, so a key that a template wrote statically
is removed at runtime. A later rebuild of a configuration that still lists that
key compiles it back in; management keys must not be compiled into the target
configuration.

### 8.3 Manager and target records

The trust store has two directions and they are not symmetric:

- A `Manager` record is a management public key accepted by this device. Holders
  of the matching private key may manage this device.
- A `Target` record is a device this device manages. It stores the target
  identity so the daemon can pin the target certificate when it connects. It
  grants the target nothing.

Pairing one device from another creates a manager key on the target and a target
record on the manager. The target does not gain a manager record on the manager,
and the manager does not gain a target record on the target.

The manager's local target list is the authority boundary. Discovery, the public
plane and any claim in a signed info payload are advisory. Seeing a device that
was built from this manager's ISO does not add it to the target list.

A `trust.json` written by the earlier mutual model cannot be assigned a direction
without guessing, and guessing would turn a former manager into a managed device
on a target. On first start the daemon renames that file to `trust.v1.json` and
starts with an empty directional store. Devices must be paired again explicitly.

### 8.4 One-way pairing

Pairing is initiated by the manager:

1. The manager selects a management key and contacts the target.
2. The target requires the caller certificate fingerprint to equal the requested
   peer identity, rejects a management key it already owns, and stores a pending
   request with the manager's identity and management public key.
3. The target operator confirms locally. The target adds the management public
   key to its accepted manager keys.
4. The manager confirms with the code returned by the target. The manager adds
   the target identity to its managed devices.

Both screens show the same short code, derived from the two identity keys. The
code detects an on-path relay that presents different keys; the TLS key pins and
the management signature do the authentication.

When the target already accepts the presented management key, which is the case
for a target booted from the image built with that key, the target reports it and
creates no pending request. The manager then records the target in one action.
The ISO boot is the consent, so no second confirmation is needed. A target that
does not yet accept the key keeps the two-step flow.

A target provisioned by nix-connect does not need a new pairing after install,
because the trust store and management keys are carried with the identity.

### 8.5 Management request signature

The control plane keeps its pinned device certificates for transport, but
authorization no longer uses mutual identity trust. Every remote request carries
a timestamp, a nonce and one signature per management key held by the caller. The
signature covers the method, path, timestamp, nonce and the public key line
itself.

The target accepts the request if at least one signature verifies against a key
in its accepted manager list. A request without a valid signature is rejected
before dispatch. Timestamps outside a two-minute window and replayed nonces are
rejected.

This is what makes management one-way: possessing a target's identity key, or
being listed as that target's managed device, authorizes nothing.

### 8.6 Key sharing and delegation

The private side of a management group is delegated with a local, push-style
share:

1. The source device starts a share session locally and prints a random one-time
   secret and a comparison code derived from the shared public key.
2. The recipient contacts the source with the secret and an ephemeral X25519
   public key.
3. The source seals the selected management private key to that ephemeral key
   using HKDF with the secret, and returns it once.
4. The recipient decrypts, imports the key into its key set without changing its
   selection, and compares the code with the source.

The share endpoint is reachable without trust because the recipient is often not
paired yet. The secret is the authenticator, it is single use, and it expires
after five minutes. A managed target cannot pull a private key: the old remote
`ShareKey` and `ImportSharedKey` endpoints are removed. Targets never receive
private material.

### 8.7 Deploytarget ISO

The ISO embeds the selected management public key. It carries no private
material. The target daemon imports that key as its first accepted manager key on
first boot, which is why a target booted from the image can be managed without a
pairing step.

The ISO device identity is generated at boot. It is never baked into the image.

The image is not a proof of provenance. Anyone can copy the public key and run a
similar image, and such a device becomes a managed endpoint at most. It cannot
become a manager without a management private key, and it is not added to the
manager's target list until the manager pairs with it.

## 9. Device model and registration

### 9.1 Device kinds

A device is `live` while running the deploytarget ISO and `installed` after a
successful install. The public info plane advertises the kind. The kind decides
which actions are available.

### 9.2 Registration record

Registration lives on the target daemon and is the single source of truth for
what the device is managed as. Fields:

- repository URL
- branch
- local flake checkout path
- `nixosConfigurations` host attribute
- `installMode`: `pushed` or `no-commit`
- `updatesAllowed`: boolean
- reason when updates are disabled: `no-commit` or `push-failed`
- SSH user and SSH port
- configured account, used by default for SSH and consent
- last deployed revision
- timestamps

The public plane exposes only a boolean "registered". The full record is served
on the control plane to callers that present an accepted management key. The
local daemon is the only writer.

A device can register itself. The GUI and TUI allow Register on the self entry,
and the CLI accepts the local fingerprint. For an Ojuny device, the nix-connect
module option `services.nix-connect.registration` seeds `registration.json` on
first start from `OJUNY_REPO_PATH`, the branch and the hostname, so the device is
registered without a manual first action.

### 9.3 Registration transitions

A successful deploy or update moves the registration to the flake that was
deployed. On an installed device the move happens after activation and
verification, never before.

An install is the exception. The registration is staged into the new root before
the destructive phase so it survives the wipe, and the installed daemon adopts it
on first boot. A failure before the wipe discards the staged record with the live
environment.

A successful commit-mode deploy writes `installMode = pushed` and
`updatesAllowed = true`. A no-commit deploy, or a commit-mode deploy whose push
failed, writes `installMode = no-commit` and `updatesAllowed = false`.

A failed deploy or update leaves the previous record unchanged.

### 9.4 Identity and state carry-over

Before the destructive phase, the target's state directory is written into the
new root:

- device identity keypair
- management private keys and the selected key
- accepted manager keys and managed target records
- registration record
- job record
- daemon configuration, including the configured account and ports

The installed system comes up as the same device with the same registration and
the same management keys. No re-pairing and no re-registration are needed after
an install.

## 10. Actions

| Device kind | Action | Implementation | Effect | Consent |
| --- | --- | --- | --- | --- |
| live | info | control plane | read-only details | pairing |
| live | ssh | system ssh with daemon agent socket | interactive session | SSH key |
| live | deploy | target-side disko and nixos-install | wipe, install, carry identity and registration | live account is NOPASSWD, so none |
| installed | info | control plane | read-only details | pairing |
| installed | ssh | system ssh with daemon agent socket | interactive session | SSH key, password for sudo |
| installed | deploy a different flake | deploy-rs | replace system configuration, keep user files, move registration on success | sudo gate |
| installed | update | deploy-rs from the registered flake | replace system configuration from the registered branch; use and fast-forward pull the matching local checkout | sudo gate |
| installed | push | target git push | push the checked-out commits to the configured upstream branch | sudo gate |
| installed | register, change, unregister | daemon state | change the flake association | sudo gate |
| installed, no-commit | publish | local git push | link the device to a new remote and enable updates | sudo gate |
| any | key re-deploy | control plane | install the selected manager key and remove the others, keeping the target's own keys | management signature |
| local | key rotate | daemon state | create and select a new management key, keep the old keys | local socket |
| local | key select | daemon state | choose the pairing and ISO key | local socket |
| local | key share | daemon state and sealed transfer | publish the selected private key to a paired or unpaired recipient by one-time secret | local socket and secret |
| local | revoke all management privileges | daemon state | remove every accepted manager key, keep this device's own keys | polkit |

A live device has no update and no registration actions. An installed device has
no destructive reinstall action. To wipe it, boot the deploytarget ISO.

`key re-deploy` is non-interactive and can be applied to several selected devices
in list order. The selection is the scope: a device left out keeps its old keys.

`revoke all management privileges` cannot be triggered remotely. Re-enabling
management requires a new pairing from a management key.

Update and deploy-to-installed activations run with magic rollback by default
(section 15.1). Live installs do not use it, because there is no previous
generation to return to.

## 11. Consent gate

Every mutation must reproduce sudo's authorization decision for an account on the
target:

1. The target determines whether the configured account has NOPASSWD sudo. It
   runs a trivial sudo command as that account through the NixOS setuid wrapper
   at `/run/wrappers/bin/sudo`. The store copy on the daemon's PATH is not
   setuid and always fails, so it cannot be used for this check. Success means
   no password is required. A passwordless or autologin account is therefore
   authorized without a prompt when, and only when, it has NOPASSWD sudo.
2. Otherwise the frontend prompts for a username and password. The username
   defaults to the advertised account. The target checks that the user is a
   member of `wheel` and authenticates the password through PAM using a
   dedicated service name.
3. Failures are rate-limited by the daemon and by the platform's PAM lockout.
4. The password is sent over mTLS, used once, then zeroed. It is never logged,
   persisted, or included in a job record.

The gate applies to deploy, update, register, change, unregister, publish and
push.

The deploytarget ISO's live account has NOPASSWD sudo, so an ISO install requires
no password. This is not a special case; it is the same rule.

A device with no wheel account and no passwordless sudo cannot be mutated
remotely. That is intentional.

## 12. Discovery

Discovery reuses the nix-cache-discovery prober shape: configured CIDR ranges or
automatic subnet detection, a probe interval, a per-probe timeout, a worker
count, self-exclusion by identity, and a public-IP gate.

Each probe requests `GET /.nix-connect/v1/info` on the info port. A device is
listed if it returns a signed payload with a valid signature. An unpaired device
is still listed, because visibility is independent of trust.

Addresses are not assumed to be stable. The registry records the last known
address per fingerprint, and the control plane reconnects by fingerprint.

A peer is removed when its last successful probe is older than the discovery TTL.
The daemon derives the TTL as the discovery interval plus two probe timeouts plus
30 seconds, with a two-minute minimum. Status and device listing prune before
counting, and every completed scan prunes as well. A closed public-IP gate or an
empty target set does not prune.

Discovery is event-driven for local state changes. A device starting or stopping
an install updates its advertised job summary without waiting for the next scan.

Server mode adds a second observation source. The client keeps its normal LAN
observations and does not scan the VPN subnet. The server discovers its LAN to
find devices to invite to the VPN, then probes each connected peer's registered
overlay IP and publishes a signed directory snapshot over the VPN. Clients fetch
the snapshot and keep server observations separately. Endpoint selection
prefers the server-observed VPN IP for server-discovered devices when connected,
falls back to the local LAN IP on failure, and uses the local LAN IP directly
when the device is not server-discovered. SSH, remote control and remote casting
use the same resolved endpoint. `docs/server-mode.md` is authoritative for the
server-mode discovery and directory details.

## 13. Control API and jobs

### 13.1 Transport

The local API is HTTP over a Unix socket at
`/run/nix-connect/control.sock`, group `nix-connect`, mode 0660. The remote API
is HTTPS on the control port with client certificates required. Both serve the
same `/v1` schema. Some endpoints are local-only, such as publish, ISO build, key
selection and panic.

A remote request is authorized by management key signatures, not by the client
certificate. The certificate pins the caller identity for transport and for
pairing; the signature proves possession of a management private key accepted by
this device. `GET /v1/status`, `GET /v1/devices`, `POST /v1/pair/start` and
`POST /v1/keys/share/claim` are reachable without a signature; everything else
requires one.

### 13.2 Endpoints

- `GET /v1/status`
- `GET /v1/devices`
- `POST /v1/pair/start`
- `POST /v1/pair/confirm`
- `GET /v1/pair/pending`
- `POST /v1/devices/{id}/register`
- `POST /v1/devices/{id}/unregister`
- `POST /v1/devices/{id}/deploy`
- `POST /v1/devices/{id}/update`
- `POST /v1/devices/{id}/push`
- `POST /v1/devices/{id}/ssh`
- `GET /v1/devices/{id}/target`
- `POST /v1/devices/{id}/keys`
- `GET /v1/keys`
- `POST /v1/keys/{id}/select`
- `POST /v1/keys/rotate`
- `POST /v1/keys/share/start`
- `POST /v1/keys/share/claim`
- `POST /v1/keys/receive`
- `GET /v1/managers`
- `GET /v1/targets`
- `POST /v1/managers/{id}/remove`
- `POST /v1/targets/{id}/remove`
- `POST /v1/panic`
- `GET /v1/jobs`
- `GET /v1/jobs/local`
- `GET /v1/jobs/{id}`
- `GET /v1/jobs/{id}/events`
- `POST /v1/jobs/{id}/cancel`
- `POST /v1/jobs/{id}/confirm`
- `POST /v1/iso/source`
- `GET /v1/iso/source`
- `POST /v1/iso/deploytarget`
- `POST /v1/publish`

Server mode adds the VPN join, validation and signed directory endpoints
specified in `docs/server-mode.md`. The device projection also adds additive
endpoint fields for active address, address source, server-discovered state and
optional local and VPN addresses.

`GET /v1/devices/{id}/target` includes `flake`: the registered repository and
branch, local flake path, local branch, upstream URL and branch, local and
registered revisions, ahead/behind counts, and the comparison state
(`related`, `non-related`, `unavailable` or `not-registered`). The local path
comes from the registration when present, then a local-path repository, then
`/home/<account>/repos/nix-flake`. The comparison fetches the local HEAD and the
registered branch into a temporary git repository and checks for a merge base;
no shared commit produces `non-related`.

`POST /v1/devices/{id}/ssh` returns connection parameters and a short-lived agent
socket path. It does not proxy the session.

A deploy request carries `homeMode`, `homeDisk`, `homePartition`,
`homeFileSystem`, `homeEncrypt` and `homePassphrase` alongside the existing disk
and Ojuny install fields. Empty `homeMode` means `none`. `homeEncrypt` defaults
to false; a passphrase is required only when encrypting a reformat or opening an
existing LUKS partition, unless root encryption (`Encrypt` and `DiskPassphrase`)
supplies it. With root encryption enabled, an encrypted reformat reuses the root
passphrase; an existing LUKS partition with an empty `homePassphrase` opens with
the root passphrase, and a differing `homePassphrase` adds the root passphrase
as an additional key using a temporary mode-0600 key file deleted immediately.
The target validates the mode, passphrase and selected device before it runs
`regenerate-hardware`.

`GET /v1/jobs` returns local jobs, jobs this manager started on other devices,
and the own jobs of every online managed device. `GET /v1/jobs/local` returns
only the caller's jobs, so aggregation does not recurse.

`GET /v1/keys`, `POST /v1/keys/{id}/select`, `POST /v1/keys/rotate`,
`POST /v1/keys/share/start`, `POST /v1/keys/receive`, `GET /v1/managers`,
`GET /v1/targets` and `POST /v1/panic` are local-only.

### 13.3 Job model

A job has an ID, kind, owner fingerprint, target fingerprint, phase, state,
revision, timestamps, a log ring buffer, a redacted error field, the previous
system path, the canary path, the confirmation deadline, the confirmer
fingerprint and the rollback outcome.

Kinds: `install`, `deploy`, `update`, `iso`, `publish`, `push`.

States: `queued`, `preparing`, `building`, `staged`, `copying`, `handing_off`,
`installing`, `activating`, `awaiting_confirmation`, `confirming`, `verifying`,
`succeeded`, `failed`, `rolled_back`, `cancelled`, `interrupted`.

An activation job for an installed device runs in a transient systemd unit so it
survives the daemon restart caused by the activation. The daemon records the
unit name, the canary path and the deadline before starting it.

Any accepted manager key can confirm a job in `awaiting_confirmation`.
The target validates the job, the canary and the deadline, records the confirmer
and removes the canary. Confirmation does not repeat the consent gate, because
the activation was already authorized.

An install job is owned by the administration daemon during preparation. At
handoff it becomes owned by the target, and its record is written into the new
root with the identity. The new system marks it `succeeded` after verifying the
active system profile, or `failed` when verification does not match.

A deploy or update job is owned by the target from the start. The administration
device is only a viewer.

A daemon that starts and finds a job in a running state marks it `interrupted`,
unless it can verify that the active generation matches the job's staged
closure.

Logs are persisted per job, with passwords, passphrases and tokens redacted
before writing. The event stream is server-sent events with a sequence number so
a frontend can resume.

Cancel is offered before the destructive phase. Once disko starts, the UI does
not offer cancel, because a partially written disk is worse than a failed
install.

## 14. Install flow

This is the live-target path.

1. The administrator selects a discovered live device and a flake URL, branch
   and host.
2. The administrator answers the install prompts: disk, firmware, hostname,
   account, password or SSH keys, locale, keymap, timezone, swap, encryption,
   encryption passphrase, and the optional second-drive `/home` mode, disk,
   partition, filesystem, encryption and passphrase. If the selected flake does
   not include the nix-connect daemon, the warning from section 15.3 applies
   before the destructive phase.
3. The administration daemon clones the flake, prepares it if needed, and builds
   the system closure.
4. The daemon copies the closure to the target over one SSH connection, then
   stages the identity, management keys, authorized-keys file, registration, job
   record and prepared tree.
5. The target acknowledges the handoff and takes ownership of the job.
6. The target runs disko and nixos-install locally as root. No SSH session is
   held during this phase.
7. The target reboots. The installed daemon reads the carried state, verifies
   the active generation against the staged closure, and marks the job
   succeeded.
8. The registration is written as part of step 4, so it is already present when
   the new system boots.

The install uses the nixos-anywhere phase sequence: closure copy, disko
partitioning, nixos-install and verification. It does not run the nixos-anywhere
orchestrator over SSH, because that would hold the administration session for
the destructive phase and defeat the target-owned job. The target runs the same
steps locally.

The administration device is required for steps 3 and 4. After handoff it can be
shut down. A failure before handoff leaves the target untouched and the job on
the administration device.

The encryption passphrase exists only in memory on the administration device and
the target during step 6. It is sent over mTLS, used by disko, and never written
to a file, the store or the log.

## 15. Deploy and update flows

### 15.1 Update an installed device

1. The administrator selects update and the confirmation mode, automatic or
   manual, or accepts the module default.
2. The target applies the consent gate.
3. When the local checkout has a configured upstream whose repository and branch
   match the registration, the target fast-forward pulls the local checkout and
   builds from that path; otherwise it fetches the latest commit on the
   registered branch. A failed fast-forward pull stops before build or
   activation. It evaluates `nixosConfigurations.<host>` and stops if the host is
   absent.
4. The target captures the previous system path and builds the new system.
5. The target starts the deploy-rs activation in a transient systemd unit. With
   magic rollback on, the unit runs with `--magic-rollback --auto-rollback`, the
   job's confirm timeout and a job-scoped canary path.
6. After the profile switch the job becomes `awaiting_confirmation`.
7. Confirmation:
   - Automatic mode: a manager daemon polls the target's new control
     plane, verifies the identity and active generation, opens a one-shot SSH
     connection as the configured account and port, and calls the confirm
     endpoint when both checks pass.
   - Manual mode: the UI shows the control-plane and SSH check results and a
     countdown. The confirm action is enabled only after both checks pass. Any
     accepted manager key can confirm, and the operator still decides whether to
     keep the new generation.
8. Removing the canary completes the activation. The job verifies the new
   generation and succeeds.
9. If the canary is not removed before the deadline, the activation rolls back
   to the previous generation and the job fails.
10. On success the registration stays on the same repository, branch and host,
    and `last deployed revision` advances.

With magic rollback off, the manager can leave immediately after
the request. With it on, the device is needed only for the confirmation window,
not for the build or activation.

Automatic confirmation is attempted by the initiating daemon and can be taken
over by any other manager that sees the job. That is what
keeps the window survivable if the initiating device goes offline.

Magic rollback is on by default. Automatic mode uses a short timeout, proposed
at 60 seconds. Manual mode uses a much longer timeout, proposed at 10 minutes.
The module sets the default mode and both timeouts; the UI can override them per
job.

Magic rollback is automatically disabled when the new configuration does not
include the daemon, because there is no new daemon to accept the confirmation.
The UI states that it was disabled for that reason.

The SSH check uses the account and port the target advertises after activation.
It proves the administrator's normal path to the machine still works. If SSH does
not come back, the canary stays and the activation rolls back.

If reactivating the previous generation fails, the rollback wrapper sets the
previous generation as the boot generation, runs the bootloader update and
reboots. The job records that the fallback was used. The device returns on the
previous generation. A second failure requires physical access.

A reboot during the confirmation window ends the canary process. The job is
interrupted and the next boot may use the new generation, because the bootloader
was already updated. Magic rollback cannot cover that case.

### 15.2 Deploy a different flake to an installed device

This replaces the system configuration with a different flake while keeping user
files and the disk layout.

1. The administrator selects deploy and a flake URL, branch and host.
2. If a registration exists and differs, the UI warns that the system
   configuration will be replaced and names the current registration.
3. The target applies the consent gate.
4. If the selected flake does not include the nix-connect daemon, the UI warns
   that the device will leave the network after activation and requires an
   explicit confirmation.
5. The target fetches the flake, evaluates `nixosConfigurations.<host>`, builds
   and runs the deploy-rs activation profile locally.
6. The magic rollback rules in section 15.1 apply to this activation, including
   automatic disable when the new configuration lacks the daemon.
7. On success, and when the new configuration includes the daemon, the
   registration moves to the new flake with `installMode = pushed`.

If the new configuration omits the daemon, the job cannot record the move after
activation. The device leaves the network and the last record is stale. The
confirmation in step 4 states this.

There is no kexec and no disk wipe. A destructive reinstall is only available by
booting the deploytarget ISO.

### 15.3 Daemon presence

A deployed configuration that lacks the daemon drops off the network after
activation. The job record remains on the target's state directory, but no daemon
reports it. The device disappears from the list and cannot be updated. The
confirmation in step 4 states this.

## 16. Ojuny preparation, no-commit and publish

### 16.1 Adapter selection

The adapter is chosen by capability and by operation:

1. For an install, the Ojuny preparation path wins when the flake exposes the
   preparation package and template modules.
2. Otherwise an install uses the generic wrapper.
3. For an update or a deploy to an installed device, `deploy.nodes.<host>` is
   used directly when present.
4. Otherwise the target builds a local wrapper that supplies the deploy-rs
   activation profile.

### 16.2 Ojuny preparation

The Ojuny template has no disko by design, and the Ojuny installer uses disko for
both ISO paths. The prepared hardware module is therefore required for an
install and for later updates.

The flow:

1. Clone the registered URL and branch into a job directory.
2. Create a git backup ref at the pre-edit HEAD.
3. Partition and mount the target root disk. When a second-drive `/home` mode
   is selected, reformat the whole home disk—optionally with LUKS2, reusing the
   root passphrase when root encryption is enabled—or mount the existing
   partition. An existing `crypto_LUKS` partition opens as `crypthome` with the
   home passphrase or the root passphrase; when both are set and differ, the home
   passphrase opens it and the root passphrase is added as an additional key
   through a temporary mode-0600 key file deleted immediately. Normalize the
   primary user directory to `1000:100` with mode `0700` before hardware
   generation.
4. Run the template's preparation with the install prompt values.
5. The preparation writes the target hardware and disko module, the bootloader,
   the user module with the administrator's public key, the host imports, and
   `ojuny.network.deploy-rs.enable = true`. The mounted `/home` is recorded as
   `fileSystems."/home"` by the hardware generator.
6. In commit mode, stage only the files the preparation touched, commit with the
   user's git identity, and push the current branch.
7. Deploy from the pushed revision in commit mode, or from the local prepared
   tree in no-commit mode.
8. The target receives the prepared tree, including its git history, in the home
   directory at the Ojuny repository path. If the template exposes the optional
   `seed-home` application, nix-connect runs it with `--home <target home>
   --flake-path /home/<user>/<clone-path> --username <user> --hostname <host>
   --shell <shell>` so the template seeds its own home state, such as the
   `nix-settings-gui` configuration; a template without `seed-home` is left
   untouched and nix-connect writes no hardcoded GUI configuration. The target
   home ownership is then normalized to `1000:100`, and the home device is
   unmounted after the install.

The target's local checkout matches what was installed, so local rebuilds and the
settings GUI work.

### 16.3 No-commit mode

No-commit is for testing, for deploying a repository that must not be modified,
and for pre-installed devices that will be linked to an owner's remote later.

1. The UI shows an "are you sure?" confirmation before anything starts. It states
   that the remote will not contain the device configuration and that updates
   will be disabled.
2. The preparation still runs and the prepared tree still reaches the target.
3. The preparation changes remain uncommitted in the local tree. Nothing is
   pushed to the registered remote.
4. The registration records `installMode = no-commit` and
   `updatesAllowed = false`.
5. A later push done outside nix-connect does not clear the flag.

The target's checkout carries the preparation as uncommitted changes. Publish
commits them when the device is linked to a new remote.

A commit-mode push failure produces the same result after a second confirmation.
The administrator can continue with a non-updatable device or abort.

No-commit is install-only. An installed target's update pulls from the registered
remote, so a revision that was never pushed cannot be an update.

### 16.4 Publish

Publish is the supported way to link a no-commit device to its owner's remote. It
runs locally on the device, as the invoking user, using that user's normal git
authentication.

1. Verify the registration is in no-commit mode.
2. If the checkout has uncommitted preparation changes, commit them with the
   invoking user's git identity.
3. Instruct the user to create an empty repository on a git host, with no
   README, license or initial commit.
4. Prompt for the URL and verify with `git ls-remote` that the repository has no
   refs.
5. Add the URL as a remote, push the current branch, and set its upstream.
6. Verify the remote ref equals the local commit.
7. Update the registration to the new URL and branch, set
   `installMode = pushed` and `updatesAllowed = true`.

The existing upstream remote is kept, so the original template remains available
for diffs. Any failure leaves the registration unchanged. The consent gate
applies because the registration changes.

## 17. Generic flakes

A generic flake has no Ojuny preparation. Its install uses an ephemeral wrapper
flake:

- The remote flake is an input.
- The wrapper exposes `nixosConfigurations.<name>` by extending the target
  configuration with a generated disko and bootloader module.
- The wrapper also exposes `deploy.nodes.<name>` for deploy-rs.
- The wrapper is never pushed.
- The wrapper does not generate a user module and does not set
  `users.users.<account>`.

The installed system is system-only. There is no Ojuny flake in the home and no
generated user module. A generic flake that wants to stay managed must include
the nix-connect NixOS module as an input and enable it. nix-connect does not
inject the daemon into the wrapper.

nix-connect pins its own deploy-rs and disko inputs, so the user's flake does not
need them.

Updates use an ephemeral local wrapper on the target. The wrapper imports the
remote flake and supplies the deploy-rs activation profile when the flake does
not declare `deploy.nodes`. It does not invent missing filesystem or boot
settings, so a remote configuration that cannot evaluate on its own cannot be
updated.

A generic install registers the remote flake as `pushed`, because the remote is
the source of the configuration and the installation wrapper is not part of it.
Updates are allowed subject to the preflight.

The management keys are carried into the new root in
`<root>/var/lib/nix-connect/management/` and
`<root>/var/lib/nix-connect/admin_authorized_keys`. The template's sshd
configuration must include `adminAuthorizedKeyFile` through the nix-connect
module. If the user's flake does not use the module, a later rebuild can replace
the authorized keys file and remove SSH access. The design recommends that the
flake import the module, and documents the consequence.

## 18. Deploytarget ISO

A minimal NixOS live image:

- the nix-connect daemon enabled, discovery auto, public and control planes up;
- SSH enabled with the embedded management public key;
- DHCP on wired interfaces;
- NetworkManager for `nmtui` on Wi-Fi;
- auto-login on tty1 with a message explaining that `nmtui` connects Wi-Fi;
- a full-screen deploy monitor that switches to tty2 when a live deploy starts,
  shows the phase and a progress bar, exits on Escape, and uses Ojuny branding
  only when the deployed flake is an Ojuny template;
- passwordless sudo for the live account, so the consent gate permits installs;
- no desktop, no installer, no Ojuny Calamares;
- disko and nixos-install available for the target-side install;
- block devices reported through the control plane;
- the selected management public key;
- hostname `deploy-target`;
- `nix-command` and `flakes` enabled for the daemon's builds;
- identity generated at boot, never baked into the image.

Wired behavior is zero interaction: boot the target and it appears in
nix-connect. Pair it once to add it to the manager's target list. Wi-Fi behavior
requires `nmtui`, nothing else.

There is no boot-time consent code. The embedded public key is the consent, and
it only makes the target accept that manager key. Physical boot plus Secure Boot
disabled is the security boundary, and a correct Secure Boot setup
with a UEFI password is what prevents an unauthorized person from booting the
image on a machine they do not own.

The ISO is built by a management daemon as a job, so both frontends show
progress. It embeds the selected management public key. Selecting a different
key requires a new image for new targets; existing targets keep the keys they
already accepted until re-deploy.

The ISO template is a git flake URL stored as runtime state on the device,
defaulting to `github:ojuny-project/nix-connect`. It can be changed from the GUI,
the TUI, or `ncon build-iso --source URL` without rebuilding the daemon; the
daemon persists it in `config.json`. It must expose
`nixosConfigurations.deploytarget`. The daemon generates a small wrapper flake
whose only job is to import that URL, extend `deploytarget` with the selected
management public key, and build the result. The ISO version is therefore
independent of the daemon version. The target attribute remains `deploytarget`.
Because the daemon builds the source as root, the local `nix-connect` group is
the trust boundary for changing it.

## 19. Handover boundary

Handover is a separate feature for system integrators and is not implemented in
nix-connect. The integrator installs with nix-connect, tests and modifies the
device, then enables handover mode before shipping. Handover takes the
recipient's details and regenerates the user module.

Handover must leave the device in a state publish can use:

- reset the registration to `installMode = no-commit` with
  `updatesAllowed = false`, so the recipient does not inherit the integrator's
  remote;
- leave the checkout committed or clean, with the regenerated user module
  included.

The recipient then runs publish to link their own remote.

## 20. Security and threat model

- The public plane is unauthenticated by design. It is signed, which proves key
  possession and binds the fields to the key, not the hostname.
- Management is one-way. A target accepts manager public keys and grants nothing
  back. Possessing a target identity key, or being listed as a managed device,
  authorizes nothing.
- Every control request is authorized by a management key signature. The pinned
  device certificate authenticates transport and pairing only.
- A target cannot be managed remotely with its own management key. Self
  management is local.
- Key sharing is local and push-style, authenticated by a random single-use
  secret. Managed targets cannot request private keys. The recipient compares a
  code derived from the shared public key to detect substitution.
- A lost manager device is removed by rotating the key and re-deploying the new
  public key to every target. Revocation alone leaves the old key usable until it
  is removed from the targets.
- The consent gate is proof of an account on the target. On a device with
  passwordless sudo it reduces to pairing, which is the chosen behavior.
- A target that accepts a manager key already holds that public key; learning its
  own account password during a deploy is not an escalation.
- The ISO's physical boot is the consent. Secure Boot off is required, and the
  documented boundary assumes a correctly configured UEFI password and Secure
  Boot enabled after install.
- The ISO is not a proof of provenance. A copied image becomes a managed endpoint
  at most and is not added to any manager's target list without pairing.
- The encryption passphrase transits to the target because the target runs disko.
  It is never persisted, but a compromised target during install sees it.
- Deploy logs can contain store paths and build output. They are never public and
  are redacted before persistence.
- nix-connect does not read, store or manage git credentials. git runs as the
  user with the user's environment.
- A first-contact relay on the LAN is detectable by comparing the short ID on
  both screens where the target has one.
- A manager can request a mutation but cannot bypass the consent gate on a device
  without NOPASSWD sudo.
- Any accepted manager key can confirm a magic rollback job. Confirmation does
  not repeat the consent gate because the activation was already authorized.
- The SSH health check proves the manager's access path, not that every service
  is healthy.
- A compromised manager can confirm a broken configuration, but it already
  passed the gate.
- A reboot during the confirmation window bypasses magic rollback.
- Revoking all management privileges requires polkit for the calling process. A
  non-admin local user cannot trigger it, and it cannot be undone remotely.
- Server mode treats the private VPN overlay as a management LAN. Membership is
  bound to the server's selected management key; VPN membership grants network
  reachability only, not management authority. Management signatures, accepted
  manager keys, SSH keys and pinned device certificates remain required.
- The server is the WireGuard hub and sees the nix-connect traffic relayed
  through it, including SSH, remote control and remote casting when handled by
  nix-connect. Single-owner, single-key operation is accepted server trust.
- The server directory is signed and advisory like discovery. It exposes only
  VPN-discovered peers and VPN addresses, not server LAN addresses, accounts,
  registrations or logs. A compromised server can misdirect addresses but cannot
  forge a device TLS certificate.
- Server-mode traffic policy is a usability and scope boundary, not a security
  boundary: the overlay carries only nix-connect traffic, has no default route,
  DNS or NAT, and never acts as an exit node or gateway.
- The server webUI is reduced, uses home-server local PAM login over private
  HTTP, is not public and does not expose the raw daemon local socket. VPN
  membership alone does not authorize webUI mutations.

## 21. Failure modes

| Condition | Result |
| --- | --- |
| No daemon on the administration device | Frontends refuse to start and name the missing service |
| No peers discovered | Empty list, discovery continues |
| Pairing not confirmed | Nothing is stored; the request expires |
| Key sharing not confirmed | No key is transferred |
| Push rejected | Warning, optional no-commit install, updates disabled |
| Remote branch lacks the host | Update and deploy stop before building |
| Build fails | Job fails, target untouched |
| Activation fails before confirmation | Activation rolls back, job fails, registration unchanged |
| Confirmation timeout | Activation rolls back, job fails |
| SSH health check fails | No confirmation, activation rolls back |
| Confirmation after the deadline | Rejected, rollback proceeds |
| No administration device during confirmation | Activation rolls back |
| Daemon-less configuration | Magic rollback automatically disabled, warning shown |
| Rollback reactivation fails | Boot generation set to previous, reboot, job records the fallback |
| Reboot during the confirmation window | Job interrupted, next boot may use the new generation |
| Copy fails | Job fails before handoff, target untouched |
| Install fails before disko | Target untouched, retry is safe |
| Install fails during disko | Target disk is partially written, physical access is required |
| Target reboots mid-install | Job record is lost with the live environment, device does not appear |
| New system fails to boot | Device does not return, admin sees the job unresolved |
| Identity mismatch after boot | Daemon refuses to adopt the carried state and reports it |
| Wrong account | Consent gate fails, mutation refused |
| No wheel account and no NOPASSWD | Remote mutation is impossible, local fix required |
| Password lockout | Consent gate refuses until the lockout clears |
| Deployed flake lacks the daemon | Device leaves the network after activation |
| No-commit registration | Updates are disabled until publish or re-registration |
| Secure Boot enabled | The deploytarget ISO does not boot |
| Wi-Fi without nmtui | Device does not appear |
| Administration device powers off before handoff | Job is lost before the install starts |
| Server-mode VPN endpoint unreachable | Clients keep local LAN operation and retry; server directory entries expire |
| Server selected management key changes | Server re-evaluates peers; clients remove VPN configuration on key mismatch |
| Server no longer manages VPN client | Server removes peer and client removes configuration on next check |
| Server-mode peer-to-peer forward blocked | SSH, remote control and remote casting to other VPN devices fail |
| Server-mode remote control/casting ports missing | That traffic is blocked over VPN while other nix-connect ports continue |

## 22. Testing and CI gates

### 22.1 Unit tests

- identity generation, fingerprint stability, key permissions
- info payload signing and verification, including tampering
- nix-web-gui enablement propagation, signed public fields and GUI URL generation
- remote settings availability, missing-requirement tooltips, push-before-pull
  behavior and checkout clone, pull and replacement behavior
- push availability, target push jobs, upstream matching and local update
  checkout pulls
- discovery scanning, self-exclusion and the public-IP gate
- trust records, one-way pairing, the self-key rejection and request expiry
- management request signatures, including tampering, stale timestamps and
  replayed nonces
- one-time-secret key sharing, seal and open, and the single-use rule
- key selection, non-destructive rotation, re-deploy and panic
- registration transitions, including no-commit and publish
- local flake status, including ahead/behind, non-related history, missing local
  flake, unregistered devices and local path fallback
- consent gate: NOPASSWD detection, wheel check, PAM failure and rate limiting
- job state machine, interruption on restart and log redaction
- confirmation endpoint validation: paired admin, canary, deadline and replay
- magic rollback auto-disable when the configuration lacks the daemon
- rollback fallback wrapper and boot generation selection
- adapter selection and wrapper generation
- update preflight when the remote lacks the host
- server-mode primary key join and leave checks, endpoint preference and local
  fallback, signed directory verification, overlay-only route generation and
  protocol-aware remote control and remote casting port allowlisting

### 22.2 VM tests

Three-node and ISO tests:

- pair an admin and a target, fetch information and open SSH
- boot the deploytarget ISO, install a flake, verify identity and registration
  survive the reboot
- install with no-commit, verify updates are disabled, run publish to a new
  repository, verify updates are enabled
- commit-mode push failure produces a no-commit device with a warning
- update an installed device and keep user files
- magic rollback with automatic confirmation
- magic rollback timeout and rollback to the previous generation
- magic rollback with a failing SSH check
- manual confirmation from a second administration device
- rollback fallback sets the previous boot generation and reboots
- daemon-less deploy disables magic rollback with a warning
- deploy a different flake and move the registration on success
- deploy a flake without the daemon and verify the device disappears
- wrong password, absent wheel account and NOPASSWD account
- admin device shuts down after handoff and the install completes
- target reboots mid-install and the job does not claim success
- public info contains no flake URL and no account name
- server mode auto-discovers and joins a LAN client, serves a signed VPN
  directory and uses prefer-VPN with local fallback
- two VPN devices connect to each other by overlay IP for SSH and a test remote
  control/casting traffic port set
- server key change or revocation removes the VPN peer and client configuration

### 22.3 CI gates

- `go test ./...`, `go vet ./...`, gofmt
- `nix flake check` and the package builds
- the deploytarget ISO build and a QEMU boot test
- no private key material in the repository or in the ISO
- the public payload schema rejects flake URLs and account names
- a static check that `@option` annotations are attached only to plain
  assignments or direct `lib.mkIf` attribute sets, using the rules in
  `ojuny-template/docs/05-settings-gui-limitations.md`,
  `nix-settings-gui/docs/comment-syntax.md` and section 5 of this document
- a test that no install job opens an SSH session for the duration of disko or
  nixos-install
- server mode: no generated default route or DNS change, no private key material
  in the store, directory rejects account/registration/flake fields, and the
  configured non-default VPN port is honoured

## 23. Repository layout and module surface

Proposed layout:

```text
nix-connect/
  cmd/nixconnect-daemon/
  cmd/nixconnect/
  cmd/nixconnect-gui/
  internal/
    discovery/
    identity/
    pairing/
    trust/
    registry/
    jobs/
    deploy/
    ojuny/
    httpapi/
    userexec/
    iso/
  nix/
    module.nix
    iso.nix
    packages.nix
  docs/
    design.md
  tests/
    unit/
    vm/
```

NixOS module options:

- `enable`
- `infoPort`, `controlPort`
- `discovery.ranges`, `discovery.auto`, `discovery.interval`, `discovery.timeout`,
  `discovery.workers`
- `trustedNetworks`, `publicIpUrl`, `trustCheckInterval`
- `stateDir`, default `/var/lib/nix-connect`
- `pamService`
- `initialAccount`, which seeds the runtime configured account on first start
- `adminAuthorizedKey`, the management public key seeded into the authorized-keys
  file on first start
- `adminAuthorizedKeyFile`, default `${stateDir}/admin_authorized_keys`, the file
  the daemon rewrites and sshd reads
- `registration.repository`, `registration.branch`, `registration.localPath`,
  `registration.host`, which seed `registration.json` on first start; an empty
  branch resolves the checked-out branch of a local repository at runtime, and
  an empty local path derives the checkout path
- `magicRollback.enable`, default `true`
- `magicRollback.mode`, default `automatic`
- `magicRollback.automaticTimeout`, default 60 seconds
- `magicRollback.manualTimeout`, default 600 seconds
- `openFirewall`
- `package`
- `gui.enable`, `cli.enable`

Server mode is a separate `nixosModules.server` surface
(`services.nix-connect.server`), specified in `docs/server-mode.md`. It does not
change the default module. Its proposed options include a configurable VPN UDP
listen port, advertised public host and port, overlay CIDR, protocol-aware extra
nix-connect traffic ports, VPN-only directory port and home-server webUI
integration.

If the module is exposed through nix-settings-gui, annotated options follow the
documented shape rules. The CI gate in section 22.3 enforces it.

## 24. Binding limitations

1. A management key is shared by every device that holds it. Removing one holder
   requires deleting the key there and re-deploying the selected key to the
   targets that accepted it. Rotation alone does not revoke anything.
2. There is no kexec. A destructive reinstall requires booting the deploytarget
   ISO.
3. The deploytarget ISO requires Secure Boot to be disabled. Secure Boot is a
   post-install flow.
4. Private repositories are unsupported. Deployed flakes are public git URLs.
5. Handover is out of scope and belongs to a separate feature.
6. A no-commit device is not updatable until published or re-registered.
7. A generic target whose deployed flake lacks the daemon leaves the network and
   cannot be updated.
8. A target reboot during install loses the live job record. The job never
   claims success.
9. Pairing a target requires local approval on the target, unless the target
   already accepts the presented management key. A target booted from the ISO is
   in that state: the key is seeded into its manager list, no pending request is
   created, and the manager records it in one action. A device installed outside
   nix-connect needs the CLI for the initial pairing.
10. The encryption passphrase transits to the target during install.
11. Update requires the remote branch to contain `nixosConfigurations.<host>`
    and the boot and filesystem settings needed to evaluate.
12. Multi-host module naming in an Ojuny repository is the user's
    responsibility. nix-connect prepares the host it is given.
13. nix-connect does not manage git credentials, repository visibility or
    conflict resolution. It adds a remote during publish and commits and pushes
    during preparation.
14. For an install, a manager is required until handoff. It can leave after the
    target owns the install job. An update with magic rollback requires a
    manager for the confirmation window.
15. The ISO is x86_64-linux only.
16. Wi-Fi on a target requires `nmtui`.
17. The management keys are written after install. A template that does not
    authorize `<stateDir>/admin_authorized_keys` can lose SSH access on the next
    rebuild.
18. The ISO is per selected management key. Selecting a different key or creating
    a new one requires a new ISO for new targets; existing targets keep their
    accepted keys until re-deploy.
19. A device with no wheel account and no passwordless sudo cannot be mutated
    remotely.
20. The public plane reveals hostnames, addresses and SSH ports by design.
21. Magic rollback requires a manager to remain reachable for the confirmation
    window. Without one, the update rolls back.
22. Magic rollback is automatically disabled when the installed configuration
    does not include the daemon.
23. The SSH health check requires SSH and the configured account to remain
    reachable. A configuration that intentionally removes SSH triggers a
    rollback.
24. If reactivating the previous generation fails, the fallback sets it as the
    boot generation and reboots. A second failure requires physical access.
25. A reboot during the confirmation window ends magic rollback. The next boot
    may use the new generation.
26. `key re-deploy` reports per device. An offline or failed target keeps its old
    keys and must be re-deployed again.
27. Revoking all management privileges is local and needs polkit. A system
    without a running polkit daemon fails closed and the action is unavailable
    until polkit is enabled.
28. A private key share is single use, five minutes, and requires the code
    comparison to detect a substituting relay. A share that is not compared is a
    blind key import.
29. Revoking all management privileges removes the manager lines from the state
    file and from the account's `authorized_keys.d` file. A deployed
    configuration that lists a management key statically compiles it back on the
    next rebuild; management keys must be kept out of the target configuration.
30. A `trust.json` from the mutual model is kept as `trust.v1.json` and is not
    migrated, because a mutual record has no direction. Devices that were paired
    under the old model must be paired again.
31. Fingerprints contain `/` in their base64 form. Control routes receive them
    URL-escaped; a client that sends a raw fingerprint gets a 404 from the
    router.
32. LUKS is optional for both second-drive `/home` modes. The home passphrase
    transits to the target during install and is passed to `cryptsetup` on
    stdin. When root encryption is enabled, a fresh home reformat reuses the root
    passphrase; an existing LUKS partition with a differing home passphrase adds
    the root passphrase as an additional key through a temporary mode-0600 key
    file that is deleted immediately. No persistent keyfile is written. The boot
    passphrase is prompted by initrd; a missing home device or wrong passphrase
    fails the boot mount.
33. vfat and NTFS cannot be used as `/home` because they cannot carry the
    installed user's POSIX ownership. Plain and LUKS containers must hold ext4,
    btrfs, xfs or f2fs.
34. An existing `/home` with several top-level user directories and no directory
    matching the installed user stops the install with a named error instead of
    guessing which directory owns the account.
35. Server mode is single-owner, single-key and single-group. Multi-key,
    multi-group, fleet policy and multi-tenant operation are out of scope.
36. The server node must be an administration device holding the private half of
    its selected management key. Server-mode auto-join uses only that selected
    key.
37. The server needs a reachable UDP endpoint through a port forward or open
    public-host port. The VPN port is configurable. Automatic router port
    forwarding and NAT traversal are not provided.
38. The server-mode overlay is hub-and-spoke. The server is a single point of
    failure and bandwidth bottleneck, and there is no peer-to-peer NAT
    traversal.
39. Server-mode auto-join starts from LAN discovery. A device that has never
    been on the server LAN needs seeded server configuration; remote discovery
    is not provided.
40. A selected-key change on the server can disconnect remote devices until they
    are enrolled under the new key. Clients remove VPN configuration on key
    mismatch or revocation.
41. Server-mode clients do not scan the VPN subnet. The server publishes only
    VPN-discovered peers; server LAN addresses are not in the directory.
    Endpoint selection prefers the VPN IP when connected, falls back to the
    local LAN IP and uses the local LAN IP directly when the device is not
    server-discovered.
42. The server-mode VPN carries only nix-connect traffic, has no default route,
    DNS change, NAT, LAN forwarding, exit node or gateway behaviour. Traffic
    policy is usability and scope, not a security boundary.
43. Remote control and remote casting traffic travels over peer-to-peer overlay
    forwarding when handled through nix-connect and requires its protocol-aware
    TCP/UDP ports in the shared allowlist. Server mode does not implement the
    remote control/casting feature or its UI.
44. The server webUI is reduced, uses home-server local PAM login over private
    HTTP, is not public and excludes SSH, nix-settings-gui, deploytarget ISO
    build, publish and panic.

## 25. References

- `docs/server-mode.md`: server mode design, private VPN LAN, auto-join,
  server directory, endpoint selection, remote control and remote casting
  traffic, reduced webUI and server-mode limitations.
- `nix-builder-discovery/docs/design.md`: public plane, trust plane, mTLS,
  identity, pairing, control socket, security model and testing shape.
- `nix-cache-discovery/README.md`: LAN-only scope, discovery ranges and
  automatic subnet detection, public-IP filter.
- `nix-cache-discovery/internal/discovery/discovery.go`: prober API, workers,
  timeouts, self-exclusion.
- `ojuny-template/docs/00-overview.md` lines 98 to 99: the template has no disko,
  and the Ojuny installer uses disko for both ISO paths.
- `ojuny-template/docs/12-flake-module-contract.md` lines 9 to 19 and 39 to 44:
  generated module names and `ojuny.repoPath`.
- `ojuny-template/scripts/prepare-remote-repository.sh` lines 202 to 278: the
  generated disko hardware module, bootloader and deploy-rs enablement.
- `ojuny-template/modules/backend/01-system/14-deploy-rs.nix` lines 7 to 25:
  SSH, disko, deploy-rs and nixos-anywhere on the target.
- `ojuny-installer/docs/remote-deployment.md`: deploy-rs for installed targets,
  nixos-anywhere for machines without NixOS.
- `ojuny-installer/docs/unattended-install.md` lines 45 to 67, 81 to 93, 104 to
  118 and 149 to 150: install flow, settings, disk selection and LUKS handling.
- `ojuny-installer/docs/attended-install.md` lines 13 to 14 and 35 to 36: the
  attended page sequence and swap choices.
- `nixos-configs/dendrite/modules/hosts/deploy.nix`: ssh user, root activation,
  per-host ports and timeouts.
- `nixos-anywhere` `docs/quickstart.md` lines 26 and 121, and
  `src/nixos-anywhere.sh` lines 606 to 613: non-root installs require
  passwordless sudo.
- deploy-rs `src/bin/activate.rs` and `src/deploy.rs`: canary file,
  confirmation by file removal, confirm timeout and auto-rollback.
