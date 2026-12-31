# nix-connect implementation plan

Status: the asymmetric management model is implemented: one-way pairing,
directional manager and target records, management request signatures,
multi-key selection, non-destructive rotation, re-deploy and polkit-gated panic.
The local-UID/service-user model and the user-execution item remain open. The VM
tests, the package builds and the deploytarget ISO boot check pass.

This plan turns `docs/design.md` into the implementation. It is ordered so every
phase leaves a compiling repository. Each phase is one unit of work with its own
verification.

## Scope

Deliver:

- a Go module with the daemon, CLI/TUI and the GTK4 GUI
- a Nix flake with a devshell containing Go, gcc, pkg-config, GTK4, libadwaita,
  git, openssh, pamtester, deploy-rs, disko and nixos-anywhere
- the device identity, trust, registration and job state
- the public info plane, discovery and the local control API
- the control plane with pinned device certificates and management key
  signatures
- one-way pairing and management key sharing by one-time secret
- the Ojuny preparation path, no-commit mode and publish
- manager-to-target forwarding and remote job aggregation
- target-side deploy with disko and nixos-install
- target-side update with deploy-rs activation
- magic rollback with manager confirmation, SSH health check and the reboot
  fallback
- registration transitions on successful deploy and update
- a NixOS module and a deploytarget ISO expression
- unit, forwarding and NixOS tests

Non-goals:

- a complete Calamares-quality installer UI
- a signed ISO
- private repositories
- handover
- multi-host Ojuny repositories

## Acceptance criteria

1. `nix develop -c go build ./...` succeeds.
2. `nix develop -c go test ./...` succeeds.
3. `nix develop -c go vet ./...` succeeds.
4. `nix develop -c gofmt -l .` prints nothing.
5. `nix flake check` evaluates the flake and builds the packages.
6. The NixOS module evaluates for a fixture host.
7. The deploytarget ISO expression evaluates. Building the full image is left to
   CI because of its size.

## Phase 0: Toolchain and skeleton

1. Add `flake.nix` with the devshell and package outputs.
2. Add `go.mod`, `.gitignore` and the directory layout from the design.
3. Add `nix/packages.nix`, `nix/module.nix` and `nix/iso.nix` as compiling
   skeletons.
4. Run `nix develop -c go version` and record the toolchain version.

Verification: the devshell opens and Go is on PATH.

## Phase 1: Identity and state

Files:

- `internal/identity/identity.go`
- `internal/state/state.go`
- `internal/registration/registration.go`
- `internal/trust/trust.go`
- tests for each

Work:

1. Generate and load Ed25519 device identities and the management keys.
2. Derive the fingerprint and short ID.
3. Generate the self-signed TLS certificate from the identity.
4. Implement atomic JSON state writes under `/var/lib/nix-connect`.
5. Implement directional manager and target records, management key selection
   and the managed authorized-keys file, plus registration transitions including
   `installMode`, `updatesAllowed`, branch and host.

Verification: unit tests for key permissions, fingerprints, atomic writes and
registration transitions.

## Phase 2: Info plane and discovery

Files:

- `internal/info/info.go`
- `internal/discovery/discovery.go`
- `internal/registry/registry.go`

Work:

1. Sign and verify the public info payload.
2. Serve `GET /.nix-connect/v1/info` on port 5060.
3. Implement CIDR and automatic subnet discovery with workers, timeouts,
   self-exclusion and a public-IP gate interface.
4. Keep the last known address and job summary per fingerprint.

Verification: `httptest` tests for signing, tampering, discovery and
self-exclusion.

## Phase 3: Control API, pairing and key sharing

Files:

- `internal/httpapi/server.go`
- `internal/httpapi/client.go`
- `internal/pairing/pairing.go`
- `internal/agent/agent.go`
- `internal/consent/consent.go`

Work:

1. Serve the local API on `/run/nix-connect/control.sock` and the TLS API on
   port 5061.
2. Pin the peer certificate to the discovered identity and authorize each remote
   request with management key signatures.
3. Implement status, devices, register, unregister, deploy, update, ssh, keys,
   managers, targets, panic, jobs, confirm, iso and publish endpoints.
4. Implement one-way pairing, the self-key rejection and the sealed,
   one-time-secret management key share.
5. Serve every held management key through an ssh-agent socket.
6. Implement the consent gate: NOPASSWD detection and PAM through `pamtester`,
   plus the polkit check for panic.

Verification: unit tests for the pairing code, certificate pinning, consent
decisions and the API client.

## Phase 4: Jobs and deployment engines

Files:

- `internal/jobs/jobs.go`
- `internal/deploy/install.go`
- `internal/deploy/activation.go`
- `internal/deploy/wrapper.go`
- `internal/userexec/userexec.go`

Work:

1. Implement job records, phases, states, logs, SSE events and interruption on
   restart.
2. Implement the install prepare phase: clone, build, copy and stage identity,
   trust, registration and job state.
3. Implement the target-side install command.
4. Implement the activation unit, the deploy-rs canary, the confirmation
   endpoint, the SSH health check and the rollback fallback.
5. Implement the generic wrapper flake and the disko module.
6. Run git as the calling user and target commands as root.

Verification: unit tests for job transitions, canary handling, confirmation
deadlines and the rollback wrapper, using a fake runner.

## Phase 5: Ojuny preparation and publish

Files:

- `internal/ojuny/prepare.go`
- `internal/ojuny/publish.go`
- `internal/ojuny/backup.go`

Work:

1. Clone the remote branch into a job directory.
2. Create the backup ref at the pre-edit HEAD.
3. Run the template preparation or the built-in module generator.
4. Stage only the touched files and commit with the user's identity.
5. Push the current branch, or skip commit and push in no-commit mode.
6. Implement publish: verify no-commit, commit pending changes, verify an empty
   remote, push and update the registration.

Verification: tests against temporary git repositories, including push failure,
no-commit and publish.

## Phase 6: CLI and TUI

Files:

- `cmd/nixconnect/main.go`
- `internal/cli/cli.go`
- `internal/tui/tui.go`

Work:

1. Implement the commands from section 6.1 of the design.
2. Make no arguments open the TUI.
3. Implement the device list with multi-select, the action menu, job progress and
   confirmation prompts.
4. Add the key, manager, target, re-deploy and panic views.
5. Add the `ncon` symlink in the Nix package.

Verification: `go build` and a scripted client test against a fake API.

## Phase 7: GUI

Files:

- `cmd/nixconnect-gui/main.go`
- `internal/gui/gui.go`
- `internal/gui/model.go`
- `internal/gui/dialogs.go`
- `internal/gui/style.go`

Work:

1. Open a GTK4 window with a header bar, a device table, a status/detail panel and
   grouped Manage, Connect and System actions.
2. Add tooltips, keyboard accelerators and empty states.
3. Plain click selects one device, Ctrl+click marks several, and the marked
   devices drive the action. The dashboard polls every two seconds and rebuilds
   only when rendered data changed.
4. Add typed dialogs for deploy, update, register, unregister and publish.
5. Show jobs with phase, error and confirmation deadline, aggregate the managed
   devices' own jobs and preserve the selected job across refreshes.
6. Show pending pairings, accepted manager keys and managed devices with confirm
   and remove, preserving the selected row and delaying refresh after a selection.
7. Add the management key dialog: list, select, rotate, share and receive.
8. Add re-deploy keys and the panic action.
9. Build the deploytarget ISO from an output-link dialog.
10. Reuse the same client package as the TUI.

Verification: cgo build succeeds in the devshell and `go test ./internal/gui`
passes.

## Phase 8: NixOS module and ISO

Files:

- `nix/module.nix`
- `nix/iso.nix`
- `nix/packages.nix`
- `flake.nix`

Work:

1. Declare the module options from section 23.
2. Create the service user, group, state directory, socket and systemd unit.
3. Add the PAM service and firewall rules.
4. Build the deploytarget ISO expression with the daemon, SSH, DHCP,
   NetworkManager, auto-login, `nix-command`, `flakes` and the selected
   management public key.
5. Add the managed authorized-keys file and the polkit policy for panic.
6. Wire the package outputs.

Verification: `nix flake check` and a module evaluation for a fixture host.

## Phase 9: Final verification

1. Run `nix develop -c gofmt -w .`.
2. Run `nix develop -c go vet ./...`.
3. Run `nix develop -c go test ./...`.
4. Run `nix develop -c go build ./...`.
5. Run `nix flake check`.
6. Update `README.md` with the build, run and test commands.

## Implementation results

Completed:

- `flake.nix` with the devshell and the three package outputs.
- Go module and the directory layout.
- Device identity, management keys, TLS certificate and fingerprints.
- Atomic config, registration and directional trust persistence.
- Signed public info payload and the info server.
- CIDR and automatic subnet discovery with self-exclusion.
- Local control socket and the TLS control plane with peer fingerprinting and
  management request signatures.
- One-way pairing and the sealed, one-time-secret management key share.
- Consent gate with the NOPASSWD shortcut, wheel membership and PAM through
  `pamtester`, and the polkit check for panic.
- Job records, phases, logs, persistence and interruption on restart.
- Ojuny module generation, backup refs, commit, push and publish.
- Deploy-rs canary helpers, generic wrapper generation, install command helpers,
  activation helper and rollback script.
- CLI commands, the bubbletea TUI and the GTK4 client source.
- NixOS module with service, state and runtime directories, group membership,
  managed authorized keys, polkit policy, PAM service, firewall and ISO seed.
- Deploytarget ISO expression.
- Nix package build with runtime tool wrappers, and a vendor hash.
- Unit tests for identity, info, discovery, pairing, registration, state,
  consent, jobs, deploy helpers and the Ojuny adapter.
- A local integration run that starts the daemon, queries status and devices,
  and shuts down.

Remaining:

- Identify the local caller by UID and run the daemon as a service user. The
  daemon currently runs as root and treats every local socket caller as
  `local`; the module creates the `nix-connect` group but no service user. A
  privileged helper is required to keep disko, nixos-install and target writes
  working as root.
- Run git as the calling user. Git currently runs as the daemon user; the
  design's public-repository-only scope means no credentials are involved, but
  the `internal/userexec` ownership model is not implemented.

Completed after the first pass:

- The GTK4 client builds with cgo in the devshell and carries the full action
  set; the TUI and GUI match the CLI for deploy, update, register, unregister,
  publish, SSH, pairing, keys, managers, targets, jobs, re-deploy, panic, reset
  and key sharing.
- The deploytarget ISO expression and the runtime ISO job build.
- The two-node VM test passes: one-way pairing, asymmetric records, rotation,
  re-deploy and key removal.
- Key rotation and the trust-record UI flows.
- The handover-adjacent registration reset interface.
- Remote registration and unregistration forwarding.
- Publish is wired to the job engine: it verifies no-commit, commits pending
  changes, checks that the new remote is empty, pushes, verifies the remote head
  and updates the registration.
- SSH key propagation on update.
- The deploy-rs canary is created by deploy-rs after activation; the daemon
  waits for it, then opens the confirmation window.

## Deploy and update implementation

The two core actions are wired end to end.

Deploy:

- the admin daemon forwards the request to the target control plane over mTLS
- if the flake exposes `prepare-remote-repository`, the target clones it, runs
  the template preparation, builds from the prepared tree and stages that tree
  into the target home at `repos/nix-flake`; otherwise the flake is deployed
  as-is
- the target daemon builds a wrapper flake with disko and the bootloader, runs
  disko and nixos-install locally, verifies that the target root contains
  `/etc/NIXOS`, stages the identity, management keys, authorized-keys file,
  config, registration and job record into the new root, marks the job
  succeeded and reboots
- a live deploy never flips the running daemon's kind to `installed`; the next
  boot's configuration supplies the installed kind, so a retry on the live
  system always takes the install path
- the installed system returns as the same device with the same registration and
  the same management keys; sshd reads `<stateDir>/admin_authorized_keys`
- on the Ojuny install path, after the prepared tree is staged into the target
  home and its git state is set up, nix-connect invokes the template's optional
  `seed-home` app with `--home <target home> --flake-path
  /home/<user>/<clone-path> --username <user> --hostname <host> --shell <shell>`;
  templates without `seed-home` are a no-op, templates own their pre-seed
  payloads such as `nix-settings-gui/config.json`, and nix-connect writes no
  hardcoded GUI config. The target home is normalized to `1000:100` afterward

Update:

- the admin daemon forwards the request to the target control plane
- the target daemon builds a wrapper flake, builds the deploy-rs activation and
  the system closure, and starts the activation in a transient systemd unit
- the activation uses the deploy-rs canary with magic rollback and auto-rollback
- the admin daemon performs the control-plane and SSH health checks and confirms
  automatically in automatic mode
- the job survives a daemon restart in the awaiting and confirming states
- the registration remains on the same repository, branch and host

## Second-drive /home install step

The Ojuny live install path accepts an optional second-drive `/home` selection
through `httpapi.DeployRequest`:

- `homeMode`: `none`, `reformat` or `existing`; empty means `none`.
- `homeDisk`: whole disk for `reformat`.
- `homePartition`: existing partition for `existing`.
- `homeFileSystem`: `ext4`, `btrfs`, `xfs` or `f2fs` for `reformat`.
- `homeEncrypt`: optional LUKS2 for `reformat`; defaults to false.
- `homePassphrase`: LUKS2 passphrase for an encrypted `reformat` or an existing
  `crypto_LUKS` partition. Optional when root encryption supplies the passphrase
  (`Encrypt` and `DiskPassphrase`).

`internal/deploy/home.go` implements `HomeLayout`, `HomeMount`, `Prepare`,
`Normalize`, `Unmount`, `Validate` and the `lsblk`/`blkid` checks. `reformat`
runs `sgdisk --zap-all`, creates one GPT Linux partition, optionally runs
`cryptsetup luksFormat` and opens it as `crypthome`, formats it and mounts it at
`<root>/home`. When root encryption is enabled, an encrypted reformat reuses
the root passphrase instead of requiring a separate home passphrase. `existing`
reads the filesystem with `blkid`: a plain ext4, btrfs, xfs or f2fs partition
mounts directly, while `crypto_LUKS` opens `crypthome`, detects the inner
filesystem with `blkid` and mounts the mapper without formatting. An existing
LUKS partition uses the home passphrase, or the root passphrase when the home
passphrase is empty and root encryption is enabled. If both are set and differ,
the home passphrase opens the mapper and the root passphrase is added as an
additional key using a temporary mode-0600 key file deleted immediately. Both
modes reject the target disk, the live medium, mounted devices, removable/USB
media, the ESP and unsupported filesystems. LUKS is optional for both modes; a
plain existing partition does not require a passphrase. The home device is
mounted before `regenerate-hardware`; after the install the mount is removed and
the mapper is closed. No persistent keyfile is written; initrd prompts for the
boot passphrase.

The CLI adds `--home-mode`, `--home-disk`, `--home-partition`,
`--home-filesystem`, `--home-encrypt` and `--home-passphrase`. The GTK wizard
places the home controls on a separate Home drive page after Disk format. The
page hides controls for the selected mode: reformat shows the disk, filesystem
and optional encryption/passphrase, existing shows the partition and LUKS
passphrase, and none hides all home drive controls. The TUI deploy form applies
the same conditional visibility, skips hidden rows during navigation, excludes
the selected root disk (including a manually typed path) from the home disk
choices, masks passphrases, and shows only the encryption state in the summary.

`Normalize` ignores `lost+found` and hidden directories, uses a directory that
matches the user, renames a single differing directory, creates the directory
when `/home` is empty, sets mode `0700` and changes ownership recursively to
`1000:100`. Several directories with no match stop with the named error
`existing /home has multiple user directories and none matches <user>`.

The generated hardware module carries `fileSystems."/home"`. There is no disko
home entry on this route. LUKS is optional for both home modes, shared root
passphrase handling is supported, and the boot passphrase is prompted by initrd
without a persistent keyfile. The generic non-Ojuny flake install path is
unchanged.

Service tests cover plain and LUKS `reformat` and `existing`, including shared
root passphrases and the added root key case, with a fake runner. Deploy tests
cover validation, passphrase handling, temporary key-file cleanup, command order,
normalization and unmount including mapper close ordering. GUI and TUI tests
cover the separate conditional home page/rows, root disk filtering and summary
text.

## Flake branch selection

`POST /v1/flake/inspect` returns `branches` alongside `ojuny` and `hosts`.
`Service.InspectFlake` runs `git ls-remote --heads -- <repository>` with the
daemon's runner, keeps the names after `refs/heads/` and sorts them. A failed
listing returns no branches and does not fail the inspection.

The GTK deploy wizard shows the branch names below the branch entry while the
entry stays editable. Changing the flake URL re-runs the inspection after a
short delay and refreshes the list; a failed refresh shows an empty list.

The CLI carries `--branch` on `register`, `deploy` and `publish`. `register` and
`deploy` default to `main`; `publish` keeps the registered branch when the flag
is empty and falls back to `main`. The existing flag behavior is unchanged and
the branch list is additive.

One fork can serve multiple devices with one branch per device. Register and
deploy each device with its branch, and publish a no-commit device with the same
branch.

An empty `registration.branch` marks the self-registration as automatic. The
registration carries `branchAuto: true`; status, target and update resolve the
checked-out branch of a local `path:` repository with `git rev-parse
--abbrev-ref HEAD`. An explicit branch is never replaced, a failed resolution
falls back to `main`, and an update keeps the automatic flag.

## Pairing, key rotation and trust

Pairing is one-way. The manager forwards the request to the target over the
control plane with its selected management public key. The target lists the
pending request with `nixconnect pair pending` or in the TUI trust view and the
operator confirms locally. The manager then confirms with the same short code.
The target records the manager key; the manager records the target identity. The
target gains no authority over the manager.

When the target already accepts the presented key, for example a target booted
from the image built with that key, it reports the key as accepted and creates no
pending request. The manager records the target in the same action and the UI
shows it managed. This is the one-click ISO path. Other targets keep the
two-step flow.

Key management:

- `nixconnect key rotate` creates a new management key, selects it and keeps the
  old keys.
- `nixconnect key select <fingerprint>` chooses the pairing and ISO key.
- `nixconnect key redeploy <id>...` installs the selected public key on each
  target and removes every other manager key, keeping the target's own keys. It
  is non-interactive and runs in list order.
- `nixconnect key share` starts a local push share and prints a single-use secret
  and a comparison code. `nixconnect key receive <host> <secret>` imports the
  sealed key without changing the local selection.
- `nixconnect panic` removes every accepted manager key, keeps this device's own
  keys, requires polkit and cannot be undone remotely.

The manager and target lists are shown in the TUI and GUI. Removing a manager key
rewrites the authorized-keys file, so it removes SSH access as well. Removing a
target record stops listing the device but does not change the target's keys; use
re-deploy or the target's own panic for that.

## Deploytarget ISO job

`nixconnect build-iso` runs the ISO build as a job. The ISO template is a
configurable git flake URL, defaulting to `github:ojuny-project/nix-connect`; it
must expose `nixosConfigurations.deploytarget`. The daemon writes a wrapper flake
that imports the URL and extends `deploytarget` with the selected management
public key, then builds
`nixosConfigurations.deploytarget.config.system.build.isoImage`. The template
revision and the daemon revision are independent. The image carries no private
material and does not prove provenance; it only prepares the target to accept the
selected manager key.
The build uses `nix build -o <out-link>`, so the result is a Nix out-link that
points to the result directory containing `iso/deploytarget-<short-id>.iso`. The
default out-link is `deploy-target-iso` in the caller's current directory;
`--output PATH` or `-o PATH` overrides it. The daemon does not copy the image.
The same expression builds the generic image directly from the flake.

Remote jobs are recorded in `remote_jobs.json` on the administration device and
combined with local jobs in the job list.

The CLI deploy command now carries the target disk, account, administration key
and firmware. The administration key is filled from the daemon when omitted.

## Discovery freshness and self-registration

- `Service.Status` and `Service.Devices` prune registry entries older than
  `DiscoveryTTL`. The daemon sets it from the discovery interval, timeout and a
  two-minute minimum. `discovery.Prober` prunes after each completed scan, except
  when the public-IP gate is closed or no targets exist.
- Discovery is advisory. A discovered device is never added to the target list
  automatically; the info payload no longer carries a pre-pairing claim, and the
  manager's local target list is the only authority.
- `services.nix-connect.registration` seeds `registration.json` on first start when
  `repository` and `host` are set. Ojuny sets it from `OJUNY_REPO_PATH`, an empty
  automatic branch and the hostname; the daemon resolves the checked-out branch
  from that path. The GUI and TUI allow registering the self device for non-Ojuny
  installations.

## nix-web-gui integration

The NixOS module reads `services.nix-web-gui.enable` and
`services.nix-web-gui.port` with fallbacks to false and `8787` and passes
`--web-gui` and `--web-gui-port` to the daemon. The daemon stores the fields in
`config.json` and signs `web-gui` and `web-gui-port` into the public info
payload, so discovery carries them to every manager.

`httpapi.Device` exposes `webGui` and `webGuiPort`. The GTK client includes both
in its render signature and shows an `Open nix-web-gui` button in the
selected-device status panel when the target advertises nix-web-gui. The button
opens `http://<targetip>:<targetport>` through `xdg-open`, with `gio open` as a
fallback; the URL uses IPv6 brackets through `net.JoinHostPort`.

Tests cover info round trips and missing-field defaults, config normalization
and persistence, daemon flags and public info, module arguments with and
without the nix-web-gui options, device projection, URL generation and
signature changes.

## nix-settings-gui remote integration

The GTK client reads the selected device's registration through the existing
`GET /v1/devices/{id}/target` endpoint for the self device and managed peers and
caches the result in the GUI model. The status panel shows an `Open remote
settings` button. It is disabled with a tooltip listing every missing item when
`nix-settings-gui` is not installed locally, the registration is unavailable,
or the repository or branch is missing.

The button prepares `~/repos/remote/<hostname>-<shortID>`: it clones a missing
checkout, fast-forward pulls an existing checkout whose origin URL and branch
match the registration, and replaces a checkout whose URL or branch differs.
`path:` repositories are cloned from their local path. It then starts
`nix-settings-gui --remote <checkout-path>`.

nix-settings-gui adds `--remote <path>`. Remote windows keep one window per
canonical remote path, do not change the normal `flake_path` or recents, and
replace `Save & rebuild` with `Save & pre-build`, which saves and runs
`nixos-rebuild build --flake <path>#<host>` without activation, reload commands
or splash. The normal single-window flow still opens the configured flake path.

Tests cover remote checkout path naming, availability and tooltip text, clone,
fast-forward pull, URL and branch replacement, `path:` repositories, CLI parsing,
remote window keying, no config-path writes, and the pre-build command.

## Managed flake status

The registration record carries `localPath`. Live installs record
`/home/<user>/<clone-path>` after staging the prepared tree, and publish records
the checkout it pushes from. The module option
`services.nix-connect.registration.localPath` seeds the field on first start.
When it is empty, the target falls back to a local repository path in the
registration or `/home/<account>/repos/nix-flake`.

`GET /v1/devices/{id}/target` returns `flake` with the registered repository and
branch, the local checkout path, the local branch, the branch's upstream remote
URL and branch (falling back to `origin` and the checked-out branch), the local
and registered revisions, ahead and behind counts, and a comparison state:
`related`, `non-related`, `unavailable` or `not-registered`. The comparison runs
`git ls-remote` for the registered branch, fetches the local HEAD and the
registered branch into a temporary bare repository, checks for a merge base and
uses `rev-list --left-right --count`. No merge base returns `non-related`. The
temporary repository means the user's checkout is never modified, and status
reads pass `safe.directory` because the daemon can run as root.

`nixconnect flake <device>` prints the fields as text or JSON with `--json`.
The TUI detail view loads and renders the same section for managed and self
devices. The GUI extends the cached registration state with the flake status,
renders it in the selected-device panel, and invalidates the cache on rescan and
mutating actions.

Tests cover ahead, behind, diverged and non-related histories, missing local
checkouts, unregistered devices, local path and account home fallbacks, target
wiring, CLI text and JSON output, TUI detail rendering and GUI status rows.

## Managed flake push

`FlakeStatus` carries `canPush`, set only when the local branch has a configured
upstream (`@{upstream}`). `PushRequest` and `POST /v1/devices/{id}/push` create a
`push` job on the target or forward to it from a manager. The target applies the
consent gate, resolves the local checkout, requires the configured upstream and
runs `git push <remote> HEAD:refs/heads/<branch>`, then verifies the remote head
with `ls-remote` and logs the pushed revision. Uncommitted files are not
committed. The CLI exposes `nixconnect push <device>`, the TUI uses `U` and the
GUI adds a `Push changes` action enabled only by the cached flake status.

## Local flake update

Repository matching canonicalizes `path:`, absolute paths, trailing slashes,
`.git`, and common GitHub and GitLab HTTPS, SSH and flake forms. Update resolves
the local checkout and its configured upstream; when the upstream repository and
branch match the registration, it runs `git pull --ff-only --no-rebase` and
builds the target wrapper from `path:<local>` while the registration keeps the
remote repository and branch. A pull failure stops before any build or
activation. Mismatched or missing checkouts keep the existing remote build path.

Remote settings checks the selected device's flake status; when its local flake
is ahead of a matching upstream, it runs and waits for a push job before pulling
the local remote-settings checkout, prompting for the consent password. Local
uncommitted, untracked and unpushed changes in the remote-settings checkout are
discarded before the checkout is reset to the fetched remote branch.

## Test implementation results

Automated Go tests now cover identity, info, discovery, registry, state,
registration, trust, pairing, consent, jobs, deploy, ojuny, httpapi, service,
cli and tui.

Verified:

- `nix develop --command go test ./...` passes for every package.
- `nix develop --command go vet ./internal/... ./cmd/...` is clean.
- `nix develop --command gofmt -l .` prints nothing.
- `nix develop --command go build ./...` succeeds, including the GTK4 client.
- `nix build .#checks.x86_64-linux.unit-tests` passes.
- `nix build .#checks.x86_64-linux.nixconnect` passes.
- `nix build .#checks.x86_64-linux.single-node` passes.
- `nix build .#checks.x86_64-linux.two-node` passes.
- `nix build .#packages.x86_64-linux.nixconnect-gui` passes.
- `nix flake check` passes, including the deploytarget configuration and both VM
  test derivations.
- The deploytarget ISO builds and boots under QEMU; the forwarded public info
  endpoint returns the signed payload for the live device.

Added:

- `packages.nixconnect-tests`, which runs `go test ./internal/...` inside the
  Nix sandbox.
- `checks.unit-tests`, `checks.single-node` and `checks.two-node`.
- `nix/tests/single-node.nix` and `nix/tests/two-node.nix`.

The single-node and two-node NixOS VM tests pass. The two-node test exercises
discovery, one-way pairing, asymmetric manager and target records, non-destructive
rotation, re-deploy to a target and key removal.

The CLI now accepts flags after the device id for `register`, `unregister` and
`deploy`.

The nix-connect coverage file was refreshed after test implementation and marks
232 tests as existing. The remaining `existing: no` entries are mostly VM,
install, ISO, GUI and failure-path coverage that needs a quiet machine or a
second node.

## Server mode implementation

Server mode is implemented in a separate server module and programs, alongside
the LAN-only default module:

- `internal/vpn`: WireGuard key handling, overlay addressing, protocol-aware
  traffic allowlist including remote control and Moonlight/Sunshine ports,
  interface and firewall management, VPN local API and server/client managers.
- `internal/serverdir`: signed directory snapshots and observation stores.
- `internal/endpoint`: prefer-VPN endpoint resolution with local fallback.
- `cmd/nixconnect-vpn`: WireGuard server hub, peer persistence, configurable UDP
  port and public endpoint, and the local VPN API.
- `cmd/nixconnect-web`: reduced HTTP webUI with home-server header or local PAM
  login.
- `nix/module-server.nix` and `nixosModules.server`: server NixOS module with
  configurable VPN port, public endpoint, CIDR, directory port, traffic entries
  and webUI settings.
- Daemon server-mode support: LAN manageability checks with the selected
  management key, signed join/revoke endpoints, client tunnel lifecycle,
  server directory discovery and publication, and endpoint projection.
- Tests: VPN, directory, resolver, web and service server-mode unit tests, plus
  `nix/tests/server-mode.nix` VM test.
