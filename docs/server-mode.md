# nix-connect server mode design

Status: proposed, not implemented. This is a companion design to
[docs/design.md](design.md). It amends the governing design only for server mode:
the default nix-connect module and daemon remain LAN-only and unchanged unless
the server module is enabled.

Server mode lets one owner manage their own home devices when away from home. A
server node hosts a private VPN LAN and a hosted webUI. The VPN is a private
management LAN, not a way to manage another owner's devices. One server serves
one selected management key and one group of devices.

## 1. Scope

In scope:

- automatic LAN discovery of a server and its on-LAN devices
- automatic VPN enrollment for devices the server can manage with its selected
  management key
- automatic removal when a device is no longer managed by that key
- a private WireGuard overlay used only for nix-connect traffic
- peer-to-peer overlay IP connectivity between VPN devices for nix-connect
  traffic, including SSH, remote control and remote casting
- server-side discovery over the overlay and a signed directory for VPN peers
- prefer-VPN endpoint selection with local fallback
- a reduced webUI integrated into home-server with local PAM login over HTTP

Non-goals:

1. Fleet management, groups, users, roles, policy or multi-tenant use.
2. Managing someone else's devices. nix-connect is for an owner managing their
   own devices exclusively.
3. Direct management of devices across the public internet without the private
   server-mode VPN.
4. Serverless or mesh VPN topology. Peer-to-peer connectivity between VPN peers is
   provided by the server hub. A serverless peer-to-peer topology would not need
   a server and is out of scope.
5. Automatic router port forwarding or NAT traversal. The server UDP port is
   configurable and may be forwarded manually or opened on a public host.
6. Enrolling a device that has never been on the server LAN. The pairing and
   enrollment method is LAN discovery first; seeded configuration is an
   administrative path, not remote discovery.
7. Full webUI parity with the GTK client, TUI and CLI.
8. SSH terminal, nix-settings-gui integration, deploytarget ISO build, publish
   or panic in the server webUI.
9. Multi-key or multi-group server operation. Advanced fleet management belongs
   to a future Ojuny fleet variant, not home-server.
10. Implementing the remote control or remote casting feature itself. Server
    mode only carries its traffic over the VPN when the feature is used through
    nix-connect. Moonlight/Sunshine is the remote casting/remote control stack
    named by that separate feature; server mode owns its VPN transport and
    traffic allowlist entry, not its UI or protocol implementation.

## 2. Definitions

- **Server node**: the nix-connect device that runs the daemon, the VPN server
  program and the webUI integration. It counts as an administration device.
- **Primary key `K`**: the selected management key on the server node. The
  server holds its private half and uses it to sign management requests.
- **VPN LAN**: the private overlay subnet managed by the server. Every connected
  peer has a server-registered overlay IP.
- **Local observation**: a device entry discovered by the local daemon on its
  normal LAN, carrying a LAN IP.
- **Server observation**: a device entry discovered by the server over the VPN
  LAN, carrying a VPN IP. It is supplied by the server directory snapshot.
- **Server-discovered endpoint**: a device that has a server observation.
- **Connected state**: the client's VPN tunnel to the server is up with a recent
  handshake and the server directory was fetched successfully within its TTL.

Device identity is always the existing Ed25519 device fingerprint. VPN and LAN
addresses are endpoint observations, not separate identities. TLS pinning and
management signatures continue to apply.

## 3. Components

| Component | Responsibility |
| --- | --- |
| `nixconnect-daemon` | Existing identity, trust, discovery, jobs and API. New server-mode client state, auto-join/leave handling, WireGuard client lifecycle, server directory client, multi-source observations, endpoint resolver, server-side VPN peer probing and signed directory publication. |
| `nixconnect-vpn` | Server-side WireGuard hub. Peer table, overlay IP allocation and registration, join request handling, peer revocation, VPN status API, configurable UDP port and public endpoint advertisement. |
| `nixconnect-web` | Reduced hosted webUI using the daemon local API and VPN status API. Integrated into home-server, which owns HTTP and local PAM login. |
| Server NixOS module | Separate module, for example `nixosModules.server`, enabling and configuring the daemon server-mode options, the VPN program, the webUI integration, firewall rules and state directories. |

The VPN server and webUI are separate programs. They may share Go packages with
the daemon and each other. The server program uses the daemon as the authority
for identity, selected key, trust, targets and discovery; it does not own a
second trust store.

## 4. Primary key and single-group model

- `K` is the selected management key on the server node.
- The server must be an administration device: its daemon holds the private half
  of `K` and can sign management requests with it.
- Auto-join uses only `K`. Other keys the server may hold do not authorize VPN
  membership.
- A device is eligible when it accepts `K` as a manager key, using the existing
  accepted-manager check. The server records an eligible discovered device as a
  target and sends the VPN join request signed with `K`.
- If the server's selected key changes, the server re-evaluates all peers
  against the new selected key. Peers that cannot be managed under it are
  removed. Clients detect the descriptor key mismatch and remove their local VPN
  configuration.
- A server handles one selected management key and one group. The directory does
  not carry per-group policy or multi-key metadata.

## 5. Auto-join and auto-leave

### 5.1 Join flow

1. Server and client both run normal LAN discovery.
2. The server discovers the client on its LAN.
3. The server checks whether it can manage the client specifically with `K`,
   using the existing `pair/check` shape.
4. If accepted, the server records the client as a target. This reuses the
   existing one-click path for a target that already accepts the manager key.
5. The server sends a signed VPN join request to the client over the existing
   mTLS control API. The request carries the server identity and fingerprint,
   primary key fingerprint `K`, VPN public endpoint, VPN server WireGuard public
   key, overlay CIDR, assigned overlay IP and directory details.
6. The client verifies the management signature and the server identity, then
   accepts the request.
7. The client generates its WireGuard private key in daemon state and returns
   its public key in the authenticated response. The server never receives the
   client private key. The server adds the peer with its assigned `/32`.
8. The client daemon configures and starts the WireGuard interface with the
   server endpoint, overlay IP, server public key and an overlay-only route.
9. The server sees the peer connect, registers its overlay IP and begins
   probing that IP for the signed nix-connect info payload.

The client persists the server identity, public endpoint, assigned overlay IP
and the primary key fingerprint it joined under. It reconnects using that stored
information when it leaves the server LAN.

### 5.2 Leave and revalidation

- **Local loss of acceptance**: if the client no longer accepts `K` as a manager
  key, for example after key removal, panic, re-deploy of a different key or a
  trust change, it immediately stops the tunnel and removes the stored VPN
  configuration.
- **Server key change or revocation**: the client periodically checks a signed
  server-mode descriptor over the VPN. If the server's current selected
  management key fingerprint differs from the key the client joined under, or
  the server reports that the client is no longer managed or its peer was
  revoked, the client stops the tunnel and removes the stored configuration.
- **Server-side revalidation**: the server periodically rechecks that each VPN
  client still accepts `K` over the control API. A client that no longer accepts
  `K`, or a client removed from server trust, has its WireGuard peer removed.
- **Unreachable server**: a timeout or unreachable server is not evidence that
  the key changed. The client keeps the stored configuration and retries.
  Removal happens only on positive evidence. An optional grace expiry can be
  added later but is off by default.

A selected-key change can disconnect remote devices until they are re-enrolled
under the new key. That is the expected result of the one-key, one-group model.

## 6. Overlay network

Server mode uses a self-managed WireGuard hub-and-spoke overlay. Larger mesh or
control stacks such as Headscale, Nebula, NetBird or Pangolin are not used.

### 6.1 Server endpoint and port

- Clients dial outbound UDP to the server. Clients need no port forwarding.
- The server listens on one UDP port. The port is configurable through the
  server module, for example `services.nix-connect.server.vpn.port`, defaulting
  to `51820`.
- The advertised public endpoint is also configurable:
  - `vpn.publicHost`: hostname or address clients dial
  - `vpn.publicPort`: advertised UDP port, defaulting to `vpn.port`
  - a separate public port supports router port forwarding that maps an
    external port to a different internal port
- The server module opens the configured UDP port in the host firewall. Router
  forwarding or a public-host firewall rule remains an operator setup step. The
  home-server integration exposes the toggles for the endpoint and port.
- There is no automatic router port mapping and no NAT traversal.

### 6.2 Overlay addressing and forwarding

- The overlay CIDR is configurable, for example `vpn.cidr`, with a proposed
  private IPv4 default such as `10.250.0.0/24`. Startup validation rejects
  invalid CIDRs and collisions with existing interface routes.
- IPv4 is required because the existing discovery prober is IPv4-only. IPv6
  overlay support is out of scope.
- The server assigns one overlay `/32` per enrolled device and persists it.
- The server is the WireGuard endpoint for every peer and forwards over the
  overlay between peers. Every device on the VPN must be able to connect to
  every other device on the VPN by its overlay IP. This is required for SSH and
  for remote control and remote casting traffic handled through nix-connect.
- Peer-to-peer connectivity is server-relayed at the WireGuard layer. The
  forward path must allow one VPN peer to reach another VPN peer's overlay IP,
  not only client-to-server connections.
- IP forwarding is enabled only for the overlay subnet. The server does not NAT
  overlay traffic to its normal LAN or to the internet, and has no exit-node
  behaviour.

### 6.3 Traffic scope

The VPN is a private LAN, but its purpose is management traffic only. The
routing rule is a usability and scope rule, not a security boundary:

- Client WireGuard `AllowedIPs` is the overlay CIDR only. Never `0.0.0.0/0` or
  `::/0`.
- No default route is installed and the default route metric is not changed.
- No DNS is configured or changed.
- Everything outside the overlay CIDR continues through the normal routing
  table, direct or through another VPN.
- Server peer `AllowedIPs` is the assigned `/32`.
- Overlay forwarding permits only nix-connect traffic, in both directions
  between any two overlay peers:
  - daemon info port
  - daemon control port
  - SSH port
  - the ports declared by the nix-connect remote control and remote casting
    feature when Moonlight/Sunshine or equivalent traffic is handled through
    nix-connect
  - configurable entries for future nix-connect feature traffic
- The traffic allowlist is protocol-aware and supports both TCP and UDP.
  Remote control and remote casting traffic normally uses both, and the exact
  port set belongs to the remote control feature rather than being hardcoded in
  this document. The feature registers its required ports with nix-connect, and
  the server module renders the firewall and forward rules from that shared
  traffic list.
- The server forward chain allows peer-to-peer overlay flows for those ports.
  It must not restrict forwarding to the server's own ports only.
- Other forwarded overlay traffic is dropped. ICMP and DNS are not offered.
- The port list is scope hygiene. The mandatory part for preventing route
  capture and slowness is the overlay-only `AllowedIPs` and routing.

## 7. Discovery and server directory

### 7.1 Server-side discovery

- The server keeps normal LAN discovery to find devices to invite to the VPN.
- The VPN server registers an overlay IP for every connected peer.
- For the directory, the server probes each connected peer's registered overlay
  IP at `GET /.nix-connect/v1/info`. It does not need a blind sweep of the VPN
  CIDR.
- A probe must return a valid signed nix-connect info payload. The server maps
  the payload fingerprint to the peer and keeps the observation under the VPN
  IP.
- VPN directory observations are kept separately from server LAN observations.
  The directory publishes only VPN peers with VPN IPs. Server LAN addresses are
  not exposed through the VPN directory.
- The server handles one key and one group, so all enrolled VPN peers are on the
  same primary key. The directory has no multi-key grouping.

### 7.2 Signed snapshot

The server publishes a signed directory snapshot over the VPN:

- The snapshot is signed by the server device identity and carries a timestamp
  and the current VPN-discovered entries.
- Each entry carries the device fingerprint, the device's own signed info
  payload, the observed VPN IP, control port, SSH port, kind, hostname, model,
  capabilities, nix-web-gui fields and last-seen time.
- Excluded: registration URL, branch, account, logs, job detail and server LAN
  addresses.
- All VPN nodes can read the snapshot without management signatures. Reading
  the snapshot grants no management authority. It is not exposed on the
  server's public internet endpoint.
- Clients verify the server signature and each device info payload.
- Staleness follows the existing discovery TTL. The server prunes disconnected
  or stale peers; clients expire cached entries independently.

### 7.3 Client behaviour

- The client never scans the VPN subnet.
- Local LAN discovery stays on the normal LAN. The VPN interface is excluded
  from automatic local discovery prefix detection.
- The client fetches the signed snapshot over the tunnel and stores entries as
  server observations in addition to its local observations.
- The server directory is an address hint. TLS pinning to the device fingerprint
  and management signatures remain required for control connections.

## 8. Endpoint selection and listing

Selection rule:

1. If a device is server-discovered and the client is connected to the server,
   prefer the server-observed VPN IP.
2. If the preferred VPN endpoint fails or is unhealthy, fall back to the local
   LAN IP when one exists.
3. If the device is not server-discovered, use the local LAN IP directly, even
   while connected to the VPN.
4. If the client is not connected, use the local LAN IP and do not connect to
   cached server-only entries.
5. If a device exists only in the server directory and the client is connected,
   use the server VPN IP. There is no local fallback for that device.

The resolver records the last working path with a short TTL so a failed VPN path
does not add a repeated timeout to every action. A per-attempt fallback remains
the correctness rule.

Device listing requirements:

- One device row per fingerprint, even when observed from both LAN and server.
- Fields added additively to the device projection:
  - `address`: active endpoint
  - `addressSource`: `local` or `server`
  - `serverDiscovered`: boolean
  - optional `localAddress` and `vpnAddress`
  - optional fallback or active-path state
- CLI, TUI, GUI and webUI show that an endpoint is server-discovered and which
  path is active.
- All address consumers use the resolver: SSH, remote control, remote casting,
  job aggregation, rollback auto-confirm and SSH health check, and device
  listing.

Implementation shape is either a multi-source registry extension or a separate
server-directory store with the resolver merged into the device projection. The
single-address overwrite shortcut is rejected because it loses the local
observation and cannot implement fallback cleanly.

## 9. Hosted webUI

- The webUI is a separate `nixconnect-web` program integrated into home-server.
- Home-server owns the HTTP listener, local PAM login, session handling and the
  authenticated webUI route, matching the other home-server webUIs.
- Transport is plain HTTP. It is reachable on the private LAN and VPN or over
  loopback behind home-server, never on a public interface.
- `nixconnect-web` has no separate login system, password database, token flow,
  OIDC or TLS stack. It receives the authenticated user identity from the
  home-server integration.
- The webUI backend must not expose the raw privileged daemon local socket. It
  uses an explicit endpoint allowlist or a daemon API scoped for web sessions,
  with session authorization and CSRF handling from the home-server convention.
- VPN membership alone does not authorize mutations. Target devices are also VPN
  members.

Included surface:

- read-only status, device list with server-discovered and address-source
  markers, VPN peer status, jobs view, managers, targets and pending pairings
- pairing: start pairing and confirm pending or remote pairing
- key management: list keys, select key, rotate key, start share, receive share,
  remove managers and targets, and key re-deploy if kept in the basic set
- optional deploy/update forms calling the existing deploy and update API
- optional nix-web-gui link to `http://<active-address>:<port>` when the device
  advertises it; this is a browser link and depends on browser reachability

Excluded:

- SSH interactive sessions
- the remote control or remote casting UI, which is owned by its own feature
- nix-settings-gui remote settings
- deploytarget ISO build and ISO source
- publish
- panic
- full install wizard parity

## 10. NixOS module and state

Proposed server module options:

| Option | Meaning |
| --- | --- |
| `services.nix-connect.server.enable` | Enable server mode on this node |
| `services.nix-connect.server.vpn.port` | Server WireGuard UDP listen port, default 51820, configurable |
| `services.nix-connect.server.vpn.publicHost` | Hostname or address advertised to clients |
| `services.nix-connect.server.vpn.publicPort` | External advertised port, default `vpn.port` |
| `services.nix-connect.server.vpn.cidr` | Overlay IPv4 CIDR, configurable |
| `services.nix-connect.server.vpn.extraTraffic` | List of `{ port, protocol }` entries for remote control, remote casting and future nix-connect traffic ports |
| `services.nix-connect.server.directoryPort` | VPN-only directory port, configurable |
| `services.nix-connect.server.web.enable`, `listen`, `auth`, `authHeader`, `trustLoopback`, `pamService` | Home-server webUI integration settings |
| `services.nix-connect.serverClient.enable`, `vpnInterface` | Client daemon automatic VPN join and directory use |

State and keys:

- Existing daemon state remains under `/var/lib/nix-connect`.
- Server VPN and server-mode state lives in a separate directory, for example
  `/var/lib/nix-connect-server`.
- Client server association, assigned overlay IP, server identity and WireGuard
  private key live in daemon runtime state with restricted permissions.
- No private key, enrollment secret or session credential is written to the
  Nix store.
- The daemon currently runs with privileged access. Managing WireGuard needs
  `CAP_NET_ADMIN` or an equivalent helper; the existing service-user work and
  privilege split remain relevant.

## 11. Security and threat model

- The VPN is a private management LAN, not a public network. VPN membership is
  granted only to devices manageable with `K`.
- VPN membership grants network reachability, not management authority.
  Management signatures, accepted manager keys, SSH keys and pinned device
  certificates remain required.
- The server is the WireGuard hub and therefore sees the nix-connect traffic
  relayed through it, including SSH, remote control and remote casting traffic
  when those are handled through nix-connect. With one owner and one key this is
  accepted server trust.
- Remote control and remote casting are peer-to-peer at the overlay IP layer but
  relayed by the WireGuard hub. Forwarding rules must allow those flows between
  VPN peers while still excluding unrelated overlay ports.
- The signed directory is advisory, like discovery. A compromised server can
  point clients at wrong addresses but cannot forge a device TLS certificate.
- Endpoint fallback to a local LAN IP preserves connectivity when the VPN is
  unavailable. It does not bypass control-plane authorization.
- The webUI runs over private HTTP with home-server PAM authentication. It must
  not be exposed publicly and must not trust network location alone for
  mutations.
- Single-key, single-group scope is intentional. Multi-tenant or fleet policy
  is a separate product boundary.

## 12. Failure modes

| Condition | Result |
| --- | --- |
| Server UDP port not forwarded or wrong | Clients keep local LAN operation and retry; VPN does not establish |
| Server public host or port unset | Server mode cannot advertise a remote endpoint; LAN-only operation remains |
| Selected management key changes on server | Server re-evaluates peers; clients detect descriptor mismatch and remove VPN configuration |
| Client removes server key from trust | Client stops tunnel and removes stored configuration locally |
| Server unreachable during check | Client keeps configuration and retries; no removal on timeout |
| Server no longer manages client | Server removes peer and reports revocation on the next authenticated check |
| Device not known by server | Client uses local LAN IP directly |
| Device only in server directory and VPN down | Device is stale or offline; not connectable by cached VPN IP |
| VPN endpoint fails while connected | Resolver falls back to local LAN IP when present |
| Overlay CIDR collides with local route | Server or client configuration validation fails with a named error |
| Directory snapshot stale | Entries expire by TTL; server prunes disconnected peers |
| Peer-to-peer overlay forwarding blocked | SSH, remote control and remote casting to other VPN devices fail even when the directory works |
| Remote control or casting ports missing from allowlist | That traffic is blocked over VPN while other nix-connect ports continue |
| WebUI accessed without home-server login | Home-server denies access before the nix-connect UI is reached |
| WebUI requested action outside allowlist | Request is rejected; no raw daemon local socket access |

## 13. Testing and CI gates

Unit tests:

- primary key selection and manageability checks
- join request signing and acceptance
- client-generated WireGuard key handling and peer registration
- selected-key change revalidation and client removal
- local trust loss removal and unreachable server retention
- overlay route generation: only overlay CIDR, no default route, no DNS
- configurable VPN port and public port advertisement
- connected peer IP probing and signed directory snapshot verification
- local observation retention, server observation merge and TTL expiry
- endpoint selection: prefer VPN, fallback local, local direct when not
  server-discovered, server-only offline handling
- protocol-aware traffic allowlist including remote control and remote casting
  TCP and UDP ports declared by that feature
- peer-to-peer forward rule generation between any two overlay peers
- device projection source fields
- webUI allowlist and mutation authorization

NixOS VM tests:

- server and client on one LAN auto-discover, auto-join, and appear in the
  server directory over VPN
- client uses VPN IP when connected and falls back to LAN IP when VPN fails
- client leaves VPN after server key change or local key removal
- server removes peer after client no longer accepts the key
- non-overlay traffic keeps the normal route and DNS
- configured VPN port is listened on and advertised
- two VPN devices connect to each other by overlay IP for SSH and for a test
  remote-control/casting traffic port set, with server-relayed peer-to-peer
  forwarding
- directory exposes only VPN addresses and excludes account, registration and
  server LAN fields
- webUI is reachable only through the home-server authenticated route

CI gates:

- no private key material in the repository, Nix store or test fixtures
- route tests reject any generated default route or DNS change
- directory schema rejects flake URL, account and registration fields
- server module evaluation with a configurable non-default VPN port

## 14. Binding limitations

1. One server serves one selected management key and one group. Multi-key,
   multi-group and multi-tenant operation is out of scope.
2. The server node must be an administration device holding the private half of
   the selected management key.
3. The server needs a reachable UDP endpoint through a port forward or open
   public host port. The port is configurable; automatic router port forwarding
   is not provided.
4. The overlay is hub-and-spoke. The server is a single point of failure and
   bandwidth bottleneck, and there is no peer-to-peer NAT traversal.
5. Auto-join starts from LAN discovery. A device that has never been on the
   server LAN needs seeded server configuration; remote discovery is not
   provided.
6. A selected-key change can disconnect remote devices until they are enrolled
   under the new key.
7. The server only publishes VPN-discovered peers. Devices discovered only on
   the server LAN are not in the VPN directory.
8. Clients do not scan the VPN subnet. Server-only devices require the VPN to be
   active.
9. The webUI is reduced, uses home-server PAM login over private HTTP, is not
   public and excludes SSH, nix-settings-gui, ISO build, publish and panic.
10. The VPN carries only nix-connect traffic. It is not a general VPN, exit
    node, subnet router or internet gateway.
11. The VPN is a usability and management-scope feature. Traffic policy is not
    presented as a security boundary.
12. Remote control and remote casting traffic requires peer-to-peer overlay
    forwarding and its protocol-aware TCP/UDP ports in the shared traffic
    allowlist. The exact port set belongs to the remote control/casting feature.
    Server mode does not implement Moonlight/Sunshine or its UI.
13. Client WireGuard management needs network privilege; the existing daemon
    service-user and privileged-helper work remains relevant.

## 15. References

- [docs/design.md](design.md): governing LAN design, identity, pairing, trust,
  control API, jobs, discovery, security and limitations.
- [docs/implementation-plan.md](implementation-plan.md): existing implementation
  plan and verification shape.
