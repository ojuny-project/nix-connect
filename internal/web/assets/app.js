(function () {
  "use strict";

  const state = {
    section: "overview",
    csrfToken: "",
    user: "",
    status: null,
    devices: [],
    vpn: null,
    keys: [],
    managers: [],
    targets: [],
    pending: [],
    jobs: [],
    selectedDeviceId: null,
    targetInfo: null,
    targetInfoId: null,
    modalSubmit: null,
    lastPair: null,
  };

  const titles = {
    overview: ["Overview", "Server status and VPN summary"],
    devices: ["Devices", "Select a device to view details and actions"],
    vpn: ["VPN", "WireGuard hub status and connected peers"],
    keys: ["Keys", "Management keys held by this server"],
    trust: ["Trust", "Pending management pairings, accepted managers and targets"],
    jobs: ["Jobs", "Local and remote jobs tracked by the daemon"],
  };

  function esc(value) {
    return String(value == null ? "" : value)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#39;");
  }

  function attr(value) {
    return esc(value);
  }

  function formatDate(value) {
    if (!value || String(value).startsWith("0001-")) return "-";
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) return "-";
    return date.toLocaleString();
  }

  function shortId(value) {
    return String(value || "").slice(0, 8);
  }

  function toast(message, isError) {
    const node = document.getElementById("toast");
    if (!node) return;
    node.textContent = message;
    node.className = "toast" + (isError ? " error" : "");
    node.hidden = false;
    window.clearTimeout(toast.timer);
    toast.timer = window.setTimeout(function () {
      node.hidden = true;
    }, 4500);
  }

  async function api(path, options) {
    const settings = Object.assign({ method: "GET", headers: {} }, options || {});
    if (settings.body !== undefined && settings.body !== null) {
      settings.headers["Content-Type"] = "application/json";
      settings.body = JSON.stringify(settings.body);
    }
    if (settings.method !== "GET" && state.csrfToken) {
      settings.headers["X-CSRF-Token"] = state.csrfToken;
    }
    const response = await fetch(path, settings);
    const text = await response.text();
    let data = null;
    if (text) {
      try {
        data = JSON.parse(text);
      } catch (error) {
        data = { error: text };
      }
    }
    if (!response.ok) {
      const message = data && data.error ? data.error : "Request failed (" + response.status + ")";
      throw new Error(message);
    }
    return data;
  }

  async function post(path, body) {
    return api(path, { method: "POST", body: body || {} });
  }

  async function loadAll(showLoading, quiet, refreshTarget) {
    if (showLoading) {
      document.getElementById("view").innerHTML = '<div class="loading">Loading...</div>';
    }
    try {
      const results = await Promise.all([
        api("/api/status"),
        api("/api/devices"),
        api("/api/vpn/status"),
        api("/api/keys"),
        api("/api/managers"),
        api("/api/targets"),
        api("/api/pair/pending"),
        api("/api/jobs"),
      ]);
      state.status = results[0] || {};
      state.devices = results[1] || [];
      state.vpn = results[2] || {};
      state.keys = results[3] || [];
      state.managers = results[4] || [];
      state.targets = results[5] || [];
      state.pending = results[6] || [];
      state.jobs = results[7] || [];
      if (state.selectedDeviceId) {
        const exists = state.devices.some(function (device) {
          return device.id === state.selectedDeviceId;
        });
        if (!exists) {
          state.selectedDeviceId = null;
          state.targetInfo = null;
          state.targetInfoId = null;
        } else if (refreshTarget !== false || state.targetInfoId !== state.selectedDeviceId) {
          await loadTargetInfo(state.selectedDeviceId);
        }
      }
    } catch (error) {
      if (!quiet) toast(error.message, true);
    }
    render();
  }

  async function loadTargetInfo(id) {
    try {
      state.targetInfo = await api("/api/devices/" + encodeURIComponent(id) + "/target");
    } catch (error) {
      state.targetInfo = null;
    }
    state.targetInfoId = id;
  }

  function badge(text, tone) {
    return '<span class="badge ' + (tone || "") + '">' + esc(text) + "</span>";
  }

  function empty(text) {
    return '<div class="empty">' + esc(text) + "</div>";
  }

  function card(title, subtitle, body, actions) {
    return (
      '<section class="card"><div class="card-header"><div><h2>' +
      esc(title) +
      "</h2>" +
      (subtitle ? '<p class="muted">' + esc(subtitle) + "</p>" : "") +
      "</div>" +
      (actions || "") +
      "</div>" +
      body +
      "</section>"
    );
  }

  function stat(label, value, note) {
    return (
      '<div class="stat"><div class="stat-label">' +
      esc(label) +
      '</div><div class="stat-value">' +
      esc(value) +
      "</div>" +
      (note ? '<div class="stat-note">' + esc(note) + "</div>" : "") +
      "</div>"
    );
  }

  function kv(rows) {
    return (
      '<dl class="kv">' +
      rows
        .map(function (row) {
          return "<dt>" + esc(row[0]) + "</dt><dd>" + (row[1] || "-") + "</dd>";
        })
        .join("") +
      "</dl>"
    );
  }

  function field(label, name, value, type, attrs) {
    return (
      '<label class="field">' +
      esc(label) +
      '<input name="' +
      attr(name) +
      '" type="' +
      attr(type || "text") +
      '" value="' +
      attr(value == null ? "" : value) +
      '" ' +
      (attrs || "") +
      "></label>"
    );
  }

  function selectField(label, name, value, options) {
    return (
      '<label class="field">' +
      esc(label) +
      '<select name="' +
      attr(name) +
      '">' +
      options
        .map(function (option) {
          const selected = String(option) === String(value) ? " selected" : "";
          return '<option value="' + attr(option) + '"' + selected + ">" + esc(option) + "</option>";
        })
        .join("") +
      "</select></label>"
    );
  }

  function openModal(config) {
    document.getElementById("modal-title").textContent = config.title || "";
    document.getElementById("modal-subtitle").textContent = config.subtitle || "";
    document.getElementById("modal-body").innerHTML = config.body || "";
    document.getElementById("modal-actions").innerHTML = config.actions || "";
    state.modalSubmit = config.onSubmit || null;
    const form = document.getElementById("modal-form");
    form.dataset.modal = "1";
    document.getElementById("modal").classList.remove("hidden");
    const first = document.querySelector("#modal-body input, #modal-body select, #modal-body textarea");
    if (first) first.focus();
  }

  function closeModal() {
    document.getElementById("modal").classList.add("hidden");
    document.getElementById("modal-body").innerHTML = "";
    document.getElementById("modal-actions").innerHTML = "";
    state.modalSubmit = null;
  }

  function infoModal(title, subtitle, bodyHtml) {
    openModal({
      title: title,
      subtitle: subtitle,
      body: bodyHtml,
      actions: '<button class="button" type="button" data-action="close-modal">Close</button>',
      onSubmit: null,
    });
  }

  function renderOverview() {
    const status = state.status || {};
    const vpn = state.vpn || {};
    const vpnPeers = (vpn.peers || []).length;
    const connected = (vpn.peers || []).filter(function (peer) {
      return peer.connected;
    }).length;
    const cards =
      '<div class="card-grid">' +
      stat("Device", status.hostname || "-", status.shortId || "") +
      stat("Peers", status.peers != null ? status.peers : 0, "LAN and directory observations") +
      stat("Managers", status.managers != null ? status.managers : 0, "Accepted management keys") +
      stat("Targets", status.targets != null ? status.targets : 0, "Managed devices") +
      stat("VPN", vpn.enabled ? "Enabled" : "Off", vpn.enabled ? vpn.interface + " :" + vpn.listenPort : "Server mode disabled") +
      stat("VPN peers", connected + " / " + vpnPeers, vpn.publicHost ? vpn.publicHost + ":" + (vpn.publicPort || vpn.listenPort) : "No public endpoint set") +
      "</div>";
    const details =
      '<div class="split">' +
      card(
        "Server",
        "nix-connect daemon identity",
        kv([
          ["Hostname", esc(status.hostname || "-")],
          ["Fingerprint", '<span class="mono">' + esc(status.id || "-") + "</span>"],
          ["Selected key", '<span class="mono">' + esc(status.selectedKey || "-") + "</span>"],
          ["Info / control", esc((status.infoPort || 0) + " / " + (status.controlPort || 0))],
        ])
      ) +
      card(
        "VPN",
        vpn.enabled ? "Server hub health" : "Server mode is off",
        kv([
          ["Interface", esc(vpn.interface || "-")],
          ["Overlay", esc(vpn.cidr || "-")],
          ["Server address", esc(vpn.serverAddress || "-")],
          ["Public endpoint", esc((vpn.publicHost || "-") + ":" + (vpn.publicPort || vpn.listenPort || "-"))],
        ])
      ) +
      "</div>";
    const activeStates = [
      "queued",
      "preparing",
      "building",
      "staged",
      "copying",
      "handing_off",
      "installing",
      "activating",
      "awaiting_confirmation",
      "confirming",
      "verifying",
    ];
    const activeJobs = state.jobs.filter(function (job) {
      return activeStates.indexOf(job.state) >= 0;
    });
    const jobRows = activeJobs
      .map(function (job) {
        return (
          "<tr><td class=\"mono\">" +
          esc(shortId(job.id)) +
          "</td><td>" +
          esc(job.kind || "-") +
          "</td><td>" +
          esc(job.state || "-") +
          "</td><td>" +
          esc(job.phase || "-") +
          "</td><td class=\"mono\">" +
          esc(shortId(job.target || job.targetFingerprint || "-")) +
          "</td></tr>"
        );
      })
      .join("");
    const activityBody =
      (jobRows
        ? '<div class="table-wrap"><table><thead><tr><th>Job</th><th>Kind</th><th>State</th><th>Phase</th><th>Target</th></tr></thead><tbody>' +
          jobRows +
          "</tbody></table></div>"
        : empty("The daemon is idle. No active jobs.")) +
      '<div style="margin-top:0.9rem">' +
      kv([
        ["Registration", esc((status.registration && status.registration.repository) || "not registered")],
        ["Magic rollback", esc((status.magicRollback && (status.magicRollback.enable ? status.magicRollback.mode : "disabled")) || "-")],
        ["Peers / managers / targets", esc((status.peers || 0) + " / " + (status.managers || 0) + " / " + (status.targets || 0))],
      ]) +
      "</div>";
    const activity = card(
      "Daemon activity",
      "Current work and daemon state",
      activityBody,
      '<button class="button" type="button" data-action="rescan">Rescan LAN</button>'
    );
    return details + activity + cards;
  }

  function selectedDevice() {
    if (!state.selectedDeviceId) return null;
    return (
      state.devices.find(function (device) {
        return device.id === state.selectedDeviceId;
      }) || null
    );
  }

  function addressSummary(device) {
    let text = '<span class="mono">' + esc(device.address || "-") + "</span>";
    if (device.addressSource === "server") text += " " + badge("VPN", "accent");
    else if (device.addressSource === "local") text += " " + badge("LAN", "muted");
    if (device.serverDiscovered) text += " " + badge("server-discovered", "accent");
    if (device.fallback) text += " " + badge("local fallback", "warning");
    if (device.localAddress && device.localAddress !== device.address) {
      text += '<div class="muted">LAN: <span class="mono">' + esc(device.localAddress) + "</span></div>";
    }
    if (device.vpnAddress && device.vpnAddress !== device.address) {
      text += '<div class="muted">VPN: <span class="mono">' + esc(device.vpnAddress) + "</span></div>";
    }
    return text;
  }

  function renderDevices() {
    const rows = state.devices
      .map(function (device) {
        const selected = device.id === state.selectedDeviceId ? " selected" : "";
        return (
          '<tr class="device-row' +
          selected +
          '" data-action="select-device" data-id="' +
          attr(device.id) +
          '" tabindex="0"><td><strong>' +
          esc(device.hostname || "-") +
          '</strong><div class="muted mono">' +
          esc(shortId(device.id)) +
          "</div></td><td>" +
          addressSummary(device) +
          "</td><td>" +
          esc(device.kind || "-") +
          "</td><td>" +
          (device.manager ? badge("manager", "accent") : device.managed ? badge("managed", "success") : badge("unmanaged", "muted")) +
          "</td><td>" +
          (device.online ? badge("online", "success") : badge("offline", "muted")) +
          "</td><td>" +
          esc(formatDate(device.lastSeen)) +
          "</td></tr>"
        );
      })
      .join("");
    const table = rows
      ? '<div class="table-wrap"><table><thead><tr><th>Device</th><th>Address</th><th>Kind</th><th>State</th><th>Online</th><th>Last seen</th></tr></thead><tbody>' +
        rows +
        "</tbody></table></div>"
      : empty("No devices discovered yet.");
    const listCard = card(
      "Devices",
      "Devices discovered on the LAN and through the server VPN. Select one to manage it.",
      table
    );
    const device = selectedDevice();
    if (!device) {
      return (
        listCard +
        card("Actions", "Select a device above", empty("Select a device row above to see its details and actions."))
      );
    }
    const info = state.targetInfoId === device.id ? state.targetInfo : null;
    const registration = info && info.registration ? info.registration : {};
    const flake = info && info.flake ? info.flake : {};
    const registrationRows = [];
    if (registration.repository) registrationRows.push(["Repository", '<span class="mono">' + esc(registration.repository) + "</span>"]);
    if (registration.branch) registrationRows.push(["Branch", esc(registration.branch)]);
    if (registration.host) registrationRows.push(["Host", esc(registration.host)]);
    if (registration.account) registrationRows.push(["Account", esc(registration.account)]);
    if (registration.sshUser || registration.sshPort) {
      registrationRows.push(["SSH", esc((registration.sshUser || "-") + " :" + (registration.sshPort || "-"))]);
    }
    if (flake.comparison) {
      registrationRows.push(["Flake", esc(flake.comparison + (flake.error ? ": " + flake.error : ""))]);
    }
    const details =
      '<div class="device-detail">' +
      kv([
        ["Device", esc(device.hostname || "-") + ' <span class="muted mono">' + esc(shortId(device.id)) + "</span>"],
        ["Fingerprint", '<span class="mono">' + esc(device.id) + "</span>"],
        ["Address", esc(device.address || "-")],
        ["Source", esc(device.addressSource || "-")],
        ["LAN address", '<span class="mono">' + esc(device.localAddress || "-") + "</span>"],
        ["VPN address", '<span class="mono">' + esc(device.vpnAddress || "-") + "</span>"],
        ["Server-discovered", device.serverDiscovered ? "yes" : "no"],
        ["Kind", esc(device.kind || "-")],
        ["State", device.manager ? "manager" : device.managed ? "managed" : "unmanaged"],
        ["Registered", device.registered ? "yes" : "no"],
        ["Online", device.online ? "yes" : "no"],
        ["Last seen", esc(formatDate(device.lastSeen))],
      ]) +
      "</div>";
    const registrationBlock = registrationRows.length
      ? '<div style="margin-top:1rem">' + kv(registrationRows) + "</div>"
      : "";
    const actionButtons =
      '<div class="action-bar">' +
      '<button class="button" type="button" data-action="device-deploy">Deploy</button>' +
      '<button class="button" type="button" data-action="device-update">Update</button>' +
      '<button class="button ghost" type="button" data-action="device-register">Register</button>' +
      '<button class="button ghost" type="button" data-action="device-unregister">Unregister</button>' +
      (device.self ? "" : '<button class="button ghost" type="button" data-action="device-pair">Pair</button>') +
      (device.webGui && device.webGuiPort > 0 && device.address
        ? '<a class="button ghost" href="http://' +
          attr(device.address) +
          ":" +
          attr(device.webGuiPort) +
          '" target="_blank" rel="noreferrer">Web GUI</a>'
        : "") +
      (device.serverWeb && device.serverWebPort > 0 && device.address
        ? '<a class="button ghost" href="http://' +
          attr(device.address) +
          ":" +
          attr(device.serverWebPort) +
          '" target="_blank" rel="noreferrer">Open server</a>'
        : "") +
      "</div>";
    const actionsCard = card(
      "Selected device actions",
      device.hostname || shortId(device.id),
      details + registrationBlock + actionButtons
    );
    return listCard + actionsCard;
  }

  function peerHostname(id) {
    const device = state.devices.find(function (entry) {
      return entry.id === id;
    });
    return device && device.hostname ? device.hostname : "";
  }

  function renderVPN() {
    const vpn = state.vpn || {};
    if (!vpn.enabled) {
      return card("VPN", "Server mode VPN status", empty("Server mode VPN is not enabled on this node."));
    }
    const peers = (vpn.peers || []).slice().sort(function (left, right) {
      const leftHost = peerHostname(left.id) || shortId(left.id);
      const rightHost = peerHostname(right.id) || shortId(right.id);
      const order = String(leftHost).toLowerCase().localeCompare(String(rightHost).toLowerCase());
      if (order !== 0) return order;
      return String(left.id || "").localeCompare(String(right.id || ""));
    });
    const rows = peers
      .map(function (peer) {
        return (
          "<tr><td><strong>" +
          esc(peerHostname(peer.id) || "-") +
          '</strong></td><td class="mono">' +
          esc(shortId(peer.id)) +
          "</td><td class=\"mono\">" +
          esc(peer.address || "-") +
          "</td><td class=\"mono\">" +
          esc(peer.endpoint || "-") +
          "</td><td>" +
          (peer.connected ? badge("connected", "success") : badge("disconnected", "muted")) +
          "</td><td>" +
          esc(formatDate(peer.lastHandshake)) +
          "</td></tr>"
        );
      })
      .join("");
    const table = rows
      ? '<div class="table-wrap"><table><thead><tr><th>Hostname</th><th>Device</th><th>VPN address</th><th>Endpoint</th><th>State</th><th>Handshake</th></tr></thead><tbody>' +
        rows +
        "</tbody></table></div>"
      : empty("No VPN peers are registered.");
    const details =
      '<div class="card-grid">' +
      stat("Listen port", String(vpn.listenPort || "-"), "UDP") +
      stat("Public endpoint", (vpn.publicHost || "-") + ":" + (vpn.publicPort || vpn.listenPort || "-"), "") +
      stat("Overlay", vpn.cidr || "-", "Server " + (vpn.serverAddress || "-")) +
      stat("Interface", vpn.interface || "-", "") +
      "</div>";
    return card("VPN", "WireGuard hub and connected peers", details + table);
  }

  function renderKeys() {
    const rows = state.keys
      .map(function (key) {
        const selected = key.selected
          ? badge("selected", "accent")
          : '<button class="button small" type="button" data-action="select-key" data-id="' +
            attr(key.fingerprint) +
            '">Use as primary key</button>';
        return (
          '<tr class="' +
          (key.selected ? "key-selected" : "") +
          '"><td class="mono">' +
          esc(key.fingerprint) +
          "</td><td>" +
          selected +
          "</td><td>" +
          esc(formatDate(key.addedAt)) +
          '</td><td><code class="mono">' +
          esc(String(key.publicKey || "").slice(0, 48)) +
          (String(key.publicKey || "").length > 48 ? "..." : "") +
          "</code></td></tr>"
        );
      })
      .join("");
    const table = rows
      ? '<div class="table-wrap"><table><thead><tr><th>Fingerprint</th><th>Primary key</th><th>Added</th><th>Public key</th></tr></thead><tbody>' +
        rows +
        "</tbody></table></div>"
      : empty("No management keys.");
    const actions =
      '<div class="form-row">' +
      '<button class="button ghost" type="button" data-action="open-receive-key">Receive shared key</button>' +
      '<button class="button" type="button" data-action="rotate-key">Rotate key</button>' +
      '<button class="button ghost" type="button" data-action="share-key">Share selected key</button>' +
      "</div>";
    return card(
      "Management keys",
      "Keys held by this server. The selected key is the primary key used for pairing and server-mode membership.",
      table,
      actions
    );
  }

  function renderTrust() {
    const pending = state.pending || [];
    const pendingCard = card(
      "Pending management pairings",
      "Accept a manager key request sent to this server",
      pending.length
        ? '<p class="muted" style="margin-bottom:0.75rem">' +
          esc(pending.length) +
          " pending request(s). Compare the code with the manager device before accepting.</p>" +
          '<button class="button" type="button" data-action="open-pending">Accept manager key...</button>'
        : empty("No pending management pairing requests."),
      ""
    );
    const managerRows = state.managers
      .map(function (manager) {
        return (
          "<tr><td class=\"mono\">" +
          esc(manager.fingerprint) +
          "</td><td>" +
          esc(manager.label || "-") +
          "</td><td>" +
          esc(manager.source || "-") +
          "</td><td>" +
          esc(formatDate(manager.addedAt)) +
          '</td><td><button class="button small danger" type="button" data-action="remove-manager" data-id="' +
          attr(manager.fingerprint) +
          '">Remove</button></td></tr>'
        );
      })
      .join("");
    const targetRows = state.targets
      .map(function (target) {
        return (
          "<tr><td>" +
          esc(target.hostname || "-") +
          '</td><td class="mono">' +
          esc(shortId(target.fingerprint)) +
          "</td><td>" +
          esc(target.address || "-") +
          "</td><td>" +
          esc(target.kind || "-") +
          '</td><td><button class="button small danger" type="button" data-action="remove-target" data-id="' +
          attr(target.fingerprint) +
          '">Remove</button></td></tr>'
        );
      })
      .join("");
    const managers = managerRows
      ? '<div class="table-wrap"><table><thead><tr><th>Fingerprint</th><th>Label</th><th>Source</th><th>Added</th><th></th></tr></thead><tbody>' +
        managerRows +
        "</tbody></table></div>"
      : empty("No accepted managers.");
    const targets = targetRows
      ? '<div class="table-wrap"><table><thead><tr><th>Hostname</th><th>ID</th><th>Address</th><th>Kind</th><th></th></tr></thead><tbody>' +
        targetRows +
        "</tbody></table></div>"
      : empty("No managed targets.");
    return (
      pendingCard +
      card("Accepted managers", "Manager keys allowed to manage this server", managers) +
      card("Managed targets", "Devices this server manages", targets)
    );
  }

  function renderJobs() {
    const rows = state.jobs
      .map(function (job) {
        const actions = [];
        if (job.state === "awaiting_confirmation") {
          actions.push(
            '<button class="button small" type="button" data-action="confirm-job" data-id="' +
              attr(job.id) +
              '">Confirm</button>'
          );
        }
        if (["queued", "preparing", "building", "staged", "copying", "handing_off", "installing", "activating", "awaiting_confirmation"].indexOf(job.state) >= 0) {
          actions.push(
            '<button class="button small ghost" type="button" data-action="cancel-job" data-id="' +
              attr(job.id) +
              '">Cancel</button>'
          );
        }
        return (
          "<tr><td class=\"mono\">" +
          esc(shortId(job.id)) +
          "</td><td>" +
          esc(job.kind || "-") +
          "</td><td>" +
          esc(job.state || "-") +
          "</td><td>" +
          esc(job.phase || "-") +
          "</td><td class=\"mono\">" +
          esc(shortId(job.target || job.targetFingerprint || "-")) +
          "</td><td>" +
          esc(formatDate(job.updated)) +
          '</td><td><div class="actions">' +
          actions.join("") +
          "</div></td></tr>"
        );
      })
      .join("");
    const table = rows
      ? '<div class="table-wrap"><table><thead><tr><th>Job</th><th>Kind</th><th>State</th><th>Phase</th><th>Target</th><th>Updated</th><th></th></tr></thead><tbody>' +
        rows +
        "</tbody></table></div>"
      : empty("No jobs.");
    return card("Jobs", "Deploy, update, ISO, publish and push jobs", table);
  }

  let renderedSignature = "";

  function currentSignature() {
    return JSON.stringify([
      state.section,
      state.status,
      state.devices,
      state.vpn,
      state.keys,
      state.managers,
      state.targets,
      state.pending,
      state.jobs,
      state.selectedDeviceId,
      state.targetInfoId,
      state.targetInfo,
    ]);
  }

  function render(force) {
    const signature = currentSignature();
    if (!force && signature === renderedSignature) return;
    renderedSignature = signature;
    const meta = titles[state.section] || titles.overview;
    document.getElementById("page-title").textContent = meta[0];
    document.getElementById("page-subtitle").textContent = meta[1];
    document.querySelectorAll("#nav button").forEach(function (button) {
      button.classList.toggle("active", button.dataset.section === state.section);
    });
    const view = document.getElementById("view");
    if (state.section === "devices") view.innerHTML = renderDevices();
    else if (state.section === "vpn") view.innerHTML = renderVPN();
    else if (state.section === "keys") view.innerHTML = renderKeys();
    else if (state.section === "trust") view.innerHTML = renderTrust();
    else if (state.section === "jobs") view.innerHTML = renderJobs();
    else view.innerHTML = renderOverview();
  }

  function deviceModal(device, title, subtitle, body, submitLabel, onSubmit, danger) {
    openModal({
      title: title,
      subtitle: subtitle || device.hostname || shortId(device.id),
      body: body,
      actions:
        '<button class="button ghost" type="button" data-action="close-modal">Cancel</button>' +
        '<button class="button' +
        (danger ? " danger" : "") +
        '" type="submit">' +
        esc(submitLabel) +
        "</button>",
      onSubmit: onSubmit,
    });
  }

  function openDeploy(device, info) {
    const registration = (info && info.registration) || {};
    deviceModal(
      device,
      "Deploy flake",
      "Deploy a repository to " + (device.hostname || shortId(device.id)),
      '<div class="form-grid">' +
        field("Repository", "repository", registration.repository || "", "text", 'placeholder="github:owner/repo" required') +
        field("Branch", "branch", registration.branch || "main", "text", "required") +
        field("Host attribute", "host", registration.host || device.hostname || "", "text", "required") +
        field("Account", "account", registration.account || device.account || "", "text", "") +
        field("Disk (live targets)", "disk", "", "text", 'placeholder="/dev/sda"') +
        field("Sudo password", "password", "", "password", 'autocomplete="current-password"') +
        "</div>",
      "Deploy",
      async function (values) {
        const id = device.id;
        delete values.id;
        const result = await post("/api/devices/" + encodeURIComponent(id) + "/deploy", values);
        toast("Deploy job " + (result.job || "started"));
        closeModal();
        await loadAll(false);
      }
    );
  }

  function openUpdate(device, info) {
    const magic = (state.status && state.status.magicRollback) || {};
    const registration = (info && info.registration) || {};
    const summary =
      registration.repository
        ? '<div class="alert">Current registration: <code class="mono">' + esc(registration.repository) + "</code> on branch <strong>" + esc(registration.branch || "-") + "</strong> for host <strong>" + esc(registration.host || "-") + "</strong>.</div>"
        : '<div class="alert">No registration is known for this device. Register it before updating.</div>';
    deviceModal(
      device,
      "Update device",
      "Pull the registered flake and activate it on " + (device.hostname || shortId(device.id)),
      summary +
        '<div class="form-grid two">' +
        selectField("Confirmation mode", "mode", magic.mode || "automatic", ["automatic", "manual"]) +
        field("Timeout (seconds)", "timeout", magic.automaticTimeout || 60, "number", 'min="1"') +
        field("Sudo password", "password", "", "password", 'autocomplete="current-password"') +
        "</div>" +
        '<label class="checkbox-field"><input type="checkbox" name="magicRollback" value="1" ' +
        (magic.enable === false ? "" : "checked") +
        "> Use magic rollback</label>",
      "Update",
      async function (values) {
        const id = device.id;
        const body = { password: values.password || "" };
        if (values.mode) body.mode = values.mode;
        if (values.timeout) body.timeout = Number(values.timeout);
        body.magicRollback = values.magicRollback === "1";
        const result = await post("/api/devices/" + encodeURIComponent(id) + "/update", body);
        toast("Update job " + (result.job || "started"));
        closeModal();
        await loadAll(false);
      }
    );
  }

  function openRegister(device, info) {
    const registration = (info && info.registration) || {};
    deviceModal(
      device,
      "Register device",
      "Attach " + (device.hostname || shortId(device.id)) + " to a repository and host",
      '<div class="form-grid">' +
        field("Repository", "repository", registration.repository || "", "text", 'placeholder="github:owner/repo" required') +
        field("Branch", "branch", registration.branch || "main", "text", "required") +
        field("Host attribute", "host", registration.host || device.hostname || "", "text", "required") +
        field("Account", "account", registration.account || device.account || "", "text", "") +
        field("SSH user", "sshUser", registration.sshUser || cfgFallback(device.sshUser || ""), "text", "") +
        field("SSH port", "sshPort", registration.sshPort || device.sshPort || 22, "number", 'min="1" max="65535"') +
        field("Sudo password", "password", "", "password", 'autocomplete="current-password"') +
        "</div>",
      "Register",
      async function (values) {
        const id = device.id;
        const body = {
          repository: values.repository,
          branch: values.branch,
          host: values.host,
          account: values.account || "",
          sshUser: values.sshUser || "",
          sshPort: Number(values.sshPort || 0),
          password: values.password || "",
        };
        await post("/api/devices/" + encodeURIComponent(id) + "/register", body);
        toast("Device registered");
        closeModal();
        await loadAll(false);
      }
    );
  }

  function cfgFallback(value) {
    return value || "";
  }

  function openUnregister(device, info) {
    const registration = (info && info.registration) || {};
    const summary = registration.repository
      ? '<div class="alert">Unregistering removes the repository association <code class="mono">' + esc(registration.repository) + "</code> (branch " + esc(registration.branch || "-") + ", host " + esc(registration.host || "-") + "). Updates will stop until the device is registered again.</div>"
      : '<div class="alert">This device is not currently registered.</div>';
    deviceModal(
      device,
      "Unregister device",
      device.hostname || shortId(device.id),
      summary + '<div class="form-grid">' + field("Sudo password", "password", "", "password", 'autocomplete="current-password"') + "</div>",
      "Unregister",
      async function (values) {
        await post("/api/devices/" + encodeURIComponent(device.id) + "/unregister", { password: values.password || "" });
        toast("Device unregistered");
        closeModal();
        await loadAll(false);
      },
      true
    );
  }

  function openPair(device) {
    deviceModal(
      device,
      "Pair device",
      "Ask " + (device.hostname || shortId(device.id)) + " to accept this server's selected management key",
      '<p class="muted">The target must confirm the pairing locally. Both devices show the same short code to compare.</p>',
      "Start pairing",
      async function () {
        const response = await post("/api/pair/start", { peerId: device.id });
        closeModal();
        if (response.paired) {
          toast("Device paired");
        } else {
          infoModal(
            "Pairing started",
            device.hostname || shortId(device.id),
            '<div class="alert">Request <span class="mono">' +
              esc(response.id || "-") +
              '</span><br>Code: <strong class="mono">' +
              esc(response.code || "-") +
              "</strong><br>Confirm it on the target device, then return here and pair again or confirm when it appears in the target's requests.</div>"
          );
        }
        await loadAll(false);
      }
    );
  }

  function openPending() {
    if (!state.pending.length) {
      toast("No pending management pairing requests.");
      return;
    }
    const body = state.pending
      .map(function (request) {
        return (
          '<div class="card" style="margin:0"><div class="card-header"><div><h2>' +
          esc(request.hostname || "Unknown device") +
          '</h2><p class="muted mono">' +
          esc(request.peerId || request.id) +
          '</p></div></div>' +
          kv([
            ["Request", '<span class="mono">' + esc(request.id) + "</span>"],
            ["Comparison code", '<strong class="mono">' + esc(request.code || "-") + "</strong>"],
            ["Expires", esc(formatDate(request.expires))],
          ]) +
          '<div class="action-bar"><button class="button" type="button" data-action="confirm-pair" data-id="' +
          attr(request.id) +
          '" data-code="' +
          attr(request.code || "") +
          '">Accept manager key</button></div></div>'
        );
      })
      .join("");
    openModal({
      title: "Accept manager key",
      subtitle: "Compare the code with the managing device before accepting",
      body: body,
      actions: '<button class="button ghost" type="button" data-action="close-modal">Cancel</button>',
      onSubmit: null,
    });
  }

  function openReceiveKey() {
    openModal({
      title: "Receive shared manager key",
      subtitle: "Claim a one-time key share from the local nix-connect GUI or CLI",
      body:
        '<div class="form-grid">' +
        field("Source device or address", "address", "", "text", 'placeholder="hostname or IP:port" required') +
        field("One-time secret", "secret", "", "text", 'placeholder="secret printed by nix-connect key share" required') +
        "</div>" +
        '<p class="muted">The key is imported into this server key set without changing the selected key. Compare the returned code with the source device.</p>',
      actions:
        '<button class="button ghost" type="button" data-action="close-modal">Cancel</button>' +
        '<button class="button" type="submit">Receive key</button>',
      onSubmit: async function (values) {
        const response = await post("/api/keys/share/receive", {
          address: values.address,
          secret: values.secret,
        });
        closeModal();
        infoModal(
          "Management key received",
          response.source || response.sourceId || "shared key",
          '<div class="alert">Imported key from <strong>' +
            esc(response.source || response.sourceId || "unknown") +
            '</strong>.<br>Public key:<br><code class="mono">' +
            esc(response.publicKey || "-") +
            '</code><br>Comparison code: <strong class="mono">' +
            esc(response.code || "-") +
            "</strong><br>Verify this code matches the source device, then select the key under Keys if it should be primary.</div>"
        );
        await loadAll(false);
      },
    });
  }

  async function rescan() {
    const buttons = [document.getElementById("scan"), document.querySelector('[data-action="rescan"]')];
    buttons.forEach(function (button) {
      if (!button) return;
      button.disabled = true;
      button.dataset.label = button.textContent;
      if (button.id === "scan") button.textContent = "Scanning...";
    });
    try {
      const result = await post("/api/discovery/scan");
      toast("Rescan complete: " + (result.found || 0) + " device(s) found");
      await loadAll(false);
    } finally {
      buttons.forEach(function (button) {
        if (!button) return;
        button.disabled = false;
        if (button.id === "scan" && button.dataset.label) button.textContent = button.dataset.label;
      });
    }
  }

  async function action(name, id, data) {
    try {
      if (name === "rescan") {
        await rescan();
      } else if (name === "close-modal") {
        closeModal();
      } else if (name === "select-device") {
        state.selectedDeviceId = id;
        state.targetInfo = null;
        state.targetInfoId = null;
        await loadTargetInfo(id);
        render();
      } else if (name === "open-pending") {
        openPending();
      } else if (name === "open-receive-key") {
        openReceiveKey();
      } else if (name === "device-deploy" || name === "device-update" || name === "device-register" || name === "device-unregister" || name === "device-pair") {
        const device = selectedDevice();
        if (!device) return;
        const info = state.targetInfoId === device.id ? state.targetInfo : null;
        if (name === "device-deploy") openDeploy(device, info);
        else if (name === "device-update") openUpdate(device, info);
        else if (name === "device-register") openRegister(device, info);
        else if (name === "device-unregister") openUnregister(device, info);
        else if (name === "device-pair") openPair(device);
      } else if (name === "select-key") {
        await post("/api/keys/select", { fingerprint: id });
        toast("Primary key changed");
        await loadAll(false);
      } else if (name === "rotate-key") {
        const result = await post("/api/keys/rotate");
        toast("Rotated to " + (result.fingerprint || "new key"));
        await loadAll(false);
      } else if (name === "share-key") {
        const share = await post("/api/keys/share/start");
        infoModal(
          "Key share started",
          "Single-use secret, expires in five minutes",
          '<div class="alert">Source: <strong>' +
            esc((state.status && state.status.hostname) || "-") +
            '</strong><br>One-time secret: <code class="mono">' +
            esc(share.secret || "") +
            '</code><br>Comparison code: <strong class="mono">' +
            esc(share.code || "") +
            '</strong><br>On the other device run <code>nixconnect key receive &lt;this-server&gt; ' +
            esc(share.secret || "") +
            "</code></div>"
        );
      } else if (name === "remove-manager") {
        if (!window.confirm("Remove this manager key?")) return;
        await post("/api/managers/" + encodeURIComponent(id) + "/remove");
        toast("Manager removed");
        await loadAll(false);
      } else if (name === "remove-target") {
        if (!window.confirm("Remove this managed target?")) return;
        await post("/api/targets/" + encodeURIComponent(id) + "/remove");
        toast("Target removed");
        await loadAll(false);
      } else if (name === "confirm-pair") {
        await post("/api/pair/confirm", { id: id, code: data });
        closeModal();
        toast("Management pairing accepted");
        await loadAll(false);
      } else if (name === "confirm-job") {
        await post("/api/jobs/" + encodeURIComponent(id) + "/confirm");
        toast("Job confirmed");
        await loadAll(false);
      } else if (name === "cancel-job") {
        await post("/api/jobs/" + encodeURIComponent(id) + "/cancel");
        toast("Job cancelled");
        await loadAll(false);
      }
    } catch (error) {
      toast(error.message, true);
    }
  }

  document.addEventListener("click", function (event) {
    const button = event.target.closest("[data-action]");
    if (button) {
      action(button.dataset.action, button.dataset.id, button.dataset.code).catch(function (error) {
        toast(error.message, true);
      });
      return;
    }
    const nav = event.target.closest("#nav button[data-section]");
    if (nav) {
      state.section = nav.dataset.section;
      render();
    }
  });

  document.addEventListener("keydown", function (event) {
    if (event.key === "Escape") closeModal();
    if ((event.key === "Enter" || event.key === " ") && event.target.matches("tr[data-action]")) {
      event.preventDefault();
      event.target.click();
    }
  });

  document.addEventListener("submit", async function (event) {
    const form = event.target;
    if (!form || form.id !== "modal-form") return;
    event.preventDefault();
    if (!state.modalSubmit) return;
    const values = Object.fromEntries(new FormData(form).entries());
    try {
      await state.modalSubmit(values);
    } catch (error) {
      toast(error.message, true);
    }
  });

  document.getElementById("modal").addEventListener("click", function (event) {
    if (event.target.id === "modal") closeModal();
  });
  document.getElementById("modal-close").addEventListener("click", closeModal);
  document.getElementById("refresh").addEventListener("click", function () {
    loadAll(false);
  });
  document.getElementById("scan").addEventListener("click", function () {
    rescan().catch(function (error) {
      toast(error.message, true);
    });
  });

  let refreshTimer = null;

  function scheduleRefresh() {
    window.clearTimeout(refreshTimer);
    refreshTimer = window.setTimeout(async function () {
      try {
        await loadAll(false, true, false);
      } finally {
        scheduleRefresh();
      }
    }, 2000);
  }

  (async function start() {
    try {
      const session = await api("/api/session");
      state.csrfToken = session.csrfToken || "";
      state.user = session.user || document.body.dataset.user || "";
      await loadAll(true);
      scheduleRefresh();
    } catch (error) {
      toast(error.message, true);
      document.getElementById("view").innerHTML = empty("Session expired. Reload to sign in again.");
    }
  })();
})();
