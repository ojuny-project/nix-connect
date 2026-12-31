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
    lastShare: null,
    lastReceivedKey: null,
    lastPair: null,
  };

  const titles = {
    overview: ["Overview", "Server status and VPN summary"],
    devices: ["Devices", "Devices known to the server and their active endpoints"],
    vpn: ["VPN", "WireGuard hub status and connected peers"],
    pairings: ["Pairing", "Pending manager requests and new pairing starts"],
    keys: ["Keys", "Management keys held by this server"],
    trust: ["Trust", "Accepted managers and managed targets"],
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
    if (!value || value.startsWith("0001-")) return "-";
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

  async function callWithConsent(path, body) {
    try {
      return await api(path, { method: "POST", body: body });
    } catch (error) {
      if (!/password|consent|sudo|wheel|authorized/i.test(error.message)) {
        throw error;
      }
      const password = window.prompt("The target needs a sudo password. Enter it for this request (leave empty to cancel):");
      if (password === null) throw error;
      return api(path, { method: "POST", body: Object.assign({}, body, { password: password }) });
    }
  }

  async function loadAll(showLoading) {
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
    } catch (error) {
      toast(error.message, true);
    }
    render();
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
        '<dl class="kv"><dt>Hostname</dt><dd>' +
          esc(status.hostname || "-") +
          "</dd><dt>Fingerprint</dt><dd class=\"mono\">" +
          esc(status.id || "-") +
          "</dd><dt>Selected key</dt><dd class=\"mono\">" +
          esc(status.selectedKey || "-") +
          "</dd><dt>Info / control</dt><dd>" +
          esc((status.infoPort || 0) + " / " + (status.controlPort || 0)) +
          "</dd></dl>"
      ) +
      card(
        "VPN",
        vpn.enabled ? "Server hub health" : "Server mode is off",
        '<dl class="kv"><dt>Interface</dt><dd>' +
          esc(vpn.interface || "-") +
          "</dd><dt>Overlay</dt><dd>" +
          esc(vpn.cidr || "-") +
          "</dd><dt>Server address</dt><dd>" +
          esc(vpn.serverAddress || "-") +
          "</dd><dt>Directory port</dt><dd>" +
          esc((state.status && state.status.serverDirectoryPort) || "-") +
          "</dd></dl>"
      ) +
      "</div>";
    return details + cards;
  }

  function renderDevices() {
    const options = state.devices
      .filter(function (device) {
        return device.id;
      })
      .map(function (device) {
        return (
          '<option value="' +
          attr(device.id) +
          '">' +
          esc(device.hostname || shortId(device.id)) +
          "</option>"
        );
      })
      .join("");
    const rows = state.devices
      .map(function (device) {
        const address = device.address || "-";
        const source =
          device.addressSource === "server"
            ? badge("VPN", "accent")
            : device.addressSource === "local"
            ? badge("LAN", "muted")
            : "";
        const discovered = device.serverDiscovered ? badge("server-discovered", "accent") : "";
        const webGui =
          device.webGui && device.webGuiPort > 0
            ? '<a class="button small ghost" href="http://' +
              attr(device.address) +
              ":" +
              attr(device.webGuiPort) +
              '" target="_blank" rel="noreferrer">Web GUI</a>'
            : "";
        const update =
          device.managed && !device.self
            ? '<button class="button small" type="button" data-action="update-device" data-id="' +
              attr(device.id) +
              '" data-name="' +
              attr(device.hostname || shortId(device.id)) +
              '">Update</button>'
            : "";
        return (
          "<tr><td><strong>" +
          esc(device.hostname || "-") +
          '</strong><div class="muted mono">' +
          esc(shortId(device.id)) +
          '</div></td><td><span class="mono">' +
          esc(address) +
          "</span> " +
          source +
          " " +
          discovered +
          (device.fallback ? " " + badge("local fallback", "warning") : "") +
          '</td><td>' +
          esc(device.kind || "-") +
          "</td><td>" +
          (device.managed ? badge("managed", "success") : badge("unmanaged", "muted")) +
          "</td><td>" +
          (device.online ? badge("online", "success") : badge("offline", "muted")) +
          "</td><td>" +
          esc(formatDate(device.lastSeen)) +
          '</td><td><div class="actions">' +
          update +
          webGui +
          "</div></td></tr>"
        );
      })
      .join("");
    const table = rows
      ? '<div class="table-wrap"><table><thead><tr><th>Device</th><th>Address</th><th>Kind</th><th>State</th><th>Online</th><th>Last seen</th><th></th></tr></thead><tbody>' +
        rows +
        "</tbody></table></div>"
      : empty("No devices discovered yet.");
    const deploy =
      card(
        "Deploy a flake",
        "Deploy a repository to a live or installed device",
        '<form id="deploy-form" class="form-grid">' +
          '<label class="field">Device<select name="id">' +
          options +
          "</select></label>" +
          '<label class="field">Repository<input name="repository" type="text" placeholder="github:owner/repo" required></label>' +
          '<label class="field">Branch<input name="branch" type="text" value="main" required></label>' +
          '<label class="field">Host attribute<input name="host" type="text" placeholder="host" required></label>' +
          '<button class="button" type="submit">Deploy</button>' +
          "</form>"
      );
    return card("Devices", state.devices.length + " known device(s)", table) + deploy;
  }

  function renderVPN() {
    const vpn = state.vpn || {};
    if (!vpn.enabled) {
      return card("VPN", "Server mode VPN status", empty("Server mode VPN is not enabled on this node."));
    }
    const rows = (vpn.peers || [])
      .map(function (peer) {
        return (
          "<tr><td class=\"mono\">" +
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
      ? '<div class="table-wrap"><table><thead><tr><th>Device</th><th>VPN address</th><th>Endpoint</th><th>State</th><th>Handshake</th></tr></thead><tbody>' +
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

  function renderPairings() {
    const pendingRows = state.pending
      .map(function (request) {
        return (
          "<tr><td class=\"mono\">" +
          esc(shortId(request.id)) +
          "</td><td>" +
          esc(request.hostname || "-") +
          '<div class="muted mono">' +
          esc(shortId(request.peerId)) +
          "</div></td><td class=\"mono\">" +
          esc(request.code || "-") +
          "</td><td>" +
          esc(formatDate(request.expires)) +
          '</td><td><button class="button small" type="button" data-action="confirm-pair" data-id="' +
          attr(request.id) +
          '" data-code="' +
          attr(request.code || "") +
          '">Confirm</button></td></tr>'
        );
      })
      .join("");
    const pendingTable = pendingRows
      ? '<div class="table-wrap"><table><thead><tr><th>Request</th><th>Device</th><th>Code</th><th>Expires</th><th></th></tr></thead><tbody>' +
        pendingRows +
        "</tbody></table></div>"
      : empty("No pending pairing requests.");
    const deviceOptions = state.devices
      .filter(function (device) {
        return device.id && !device.self;
      })
      .map(function (device) {
        return (
          '<option value="' +
          attr(device.id) +
          '">' +
          esc(device.hostname || shortId(device.id)) +
          " (" +
          esc(shortId(device.id)) +
          ")</option>"
        );
      })
      .join("");
    const pairForm =
      '<form id="pair-start-form" class="inline-form">' +
      '<label class="field">Device<select name="peerId">' +
      (deviceOptions || '<option value="">No devices</option>') +
      "</select></label>" +
      '<button class="button" type="submit" ' +
      (deviceOptions ? "" : "disabled") +
      ">Start pairing</button></form>";
    const pairResult = state.lastPair
      ? '<div class="alert">Pairing request ' +
        esc(state.lastPair.id || "") +
        " code " +
        '<strong class="mono">' +
        esc(state.lastPair.code || "-") +
        "</strong>" +
        (state.lastPair.paired ? " (already accepted)" : " - confirm it on the target, then confirm here.") +
        "</div>"
      : "";
    const managerKeyForm =
      card(
        "Accept a manager key",
        "Receive a management key shared from the local nix-connect GUI or CLI",
        '<form id="receive-key-form" class="form-grid">' +
          '<label class="field">Source device or address<input name="address" type="text" placeholder="hostname or IP:port" required></label>' +
          '<label class="field">One-time secret<input name="secret" type="text" placeholder="secret from key share" required></label>' +
          '<button class="button" type="submit">Receive key</button>' +
          "</form>" +
          (state.lastReceivedKey
            ? '<div class="alert">Received key from ' +
              esc(state.lastReceivedKey.source || state.lastReceivedKey.sourceId || "unknown source") +
              " (fingerprint " +
              esc(state.lastReceivedKey.publicKey || "-") +
              "). Comparison code: <strong class=\"mono\">" +
              esc(state.lastReceivedKey.code || "-") +
              "</strong></div>"
            : "")
      );
    return (
      card("Pending pairings", "Manager keys waiting for local confirmation", pendingTable) +
      card("Start pairing", "Ask another discovered device to accept this server as a manager", pairForm + pairResult) +
      managerKeyForm
    );
  }

  function renderKeys() {
    const rows = state.keys
      .map(function (key) {
        const selected = key.selected
          ? badge("selected", "accent")
          : '<button class="button small ghost" type="button" data-action="select-key" data-id="' +
            attr(key.fingerprint) +
            '">Select</button>';
        return (
          "<tr><td class=\"mono\">" +
          esc(key.fingerprint) +
          "</td><td>" +
          selected +
          "</td><td>" +
          esc(formatDate(key.addedAt)) +
          '</td><td><code class="mono">' +
          esc(String(key.publicKey || "").slice(0, 42)) +
          (String(key.publicKey || "").length > 42 ? "..." : "") +
          "</code></td></tr>"
        );
      })
      .join("");
    const table = rows
      ? '<div class="table-wrap"><table><thead><tr><th>Fingerprint</th><th>State</th><th>Added</th><th>Public key</th></tr></thead><tbody>' +
        rows +
        "</tbody></table></div>"
      : empty("No management keys.");
    const actions =
      '<div class="form-row">' +
      '<button class="button" type="button" data-action="rotate-key">Rotate key</button>' +
      '<button class="button ghost" type="button" data-action="share-key">Share selected key</button>' +
      "</div>";
    const share = state.lastShare
      ? '<div class="alert">Share started. Secret: <strong class="mono">' +
        esc(state.lastShare.secret || "") +
        '</strong><br>Comparison code: <strong class="mono">' +
        esc(state.lastShare.code || "") +
        "</strong><br>On the other device run <code>nixconnect key receive &lt;this-server&gt; " +
        esc(state.lastShare.secret || "") +
        "</code></div>"
      : "";
    return (
      card("Management keys", "Keys held by this server; the selected key is the primary key", table, actions) +
      share +
      card(
        "Receive shared key",
        "Import a key shared by another nix-connect device",
        '<form id="receive-key-form" class="form-grid">' +
          '<label class="field">Source device or address<input name="address" type="text" placeholder="hostname or IP:port" required></label>' +
          '<label class="field">One-time secret<input name="secret" type="text" required></label>' +
          '<button class="button" type="submit">Receive key</button>' +
          "</form>" +
          (state.lastReceivedKey
            ? '<div class="alert">Imported key from ' +
              esc(state.lastReceivedKey.source || state.lastReceivedKey.sourceId || "unknown") +
              ". Verify code <strong class=\"mono\">" +
              esc(state.lastReceivedKey.code || "-") +
              "</strong> with the source device.</div>"
            : "")
      )
    );
  }

  function renderTrust() {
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

  function render() {
    const meta = titles[state.section] || titles.overview;
    document.getElementById("page-title").textContent = meta[0];
    document.getElementById("page-subtitle").textContent = meta[1];
    document.querySelectorAll("#nav button").forEach(function (button) {
      button.classList.toggle("active", button.dataset.section === state.section);
    });
    const view = document.getElementById("view");
    if (state.section === "devices") view.innerHTML = renderDevices();
    else if (state.section === "vpn") view.innerHTML = renderVPN();
    else if (state.section === "pairings") view.innerHTML = renderPairings();
    else if (state.section === "keys") view.innerHTML = renderKeys();
    else if (state.section === "trust") view.innerHTML = renderTrust();
    else if (state.section === "jobs") view.innerHTML = renderJobs();
    else view.innerHTML = renderOverview();
  }

  async function action(name, id, data) {
    try {
      if (name === "select-key") {
        await api("/api/keys/" + encodeURIComponent(id) + "/select", { method: "POST" });
        toast("Key selected");
      } else if (name === "rotate-key") {
        const result = await api("/api/keys/rotate", { method: "POST" });
        toast("Rotated to " + (result.fingerprint || "new key"));
      } else if (name === "share-key") {
        state.lastShare = await api("/api/keys/share/start", { method: "POST" });
        toast("Key share started");
      } else if (name === "remove-manager") {
        if (!window.confirm("Remove this manager key?")) return;
        await api("/api/managers/" + encodeURIComponent(id) + "/remove", { method: "POST" });
        toast("Manager removed");
      } else if (name === "remove-target") {
        if (!window.confirm("Remove this managed target?")) return;
        await api("/api/targets/" + encodeURIComponent(id) + "/remove", { method: "POST" });
        toast("Target removed");
      } else if (name === "confirm-pair") {
        await api("/api/pair/confirm", { method: "POST", body: { id: id, code: data } });
        toast("Pairing confirmed");
      } else if (name === "update-device") {
        const result = await callWithConsent("/api/devices/" + encodeURIComponent(id) + "/update", {});
        toast("Update job " + (result.job || "started"));
      } else if (name === "confirm-job") {
        await api("/api/jobs/" + encodeURIComponent(id) + "/confirm", { method: "POST" });
        toast("Job confirmed");
      } else if (name === "cancel-job") {
        await api("/api/jobs/" + encodeURIComponent(id) + "/cancel", { method: "POST" });
        toast("Job cancelled");
      } else {
        return;
      }
      await loadAll(false);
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

  document.addEventListener("submit", async function (event) {
    const form = event.target;
    if (!form || !form.id) return;
    event.preventDefault();
    const values = Object.fromEntries(new FormData(form).entries());
    try {
      if (form.id === "deploy-form") {
        const id = values.id;
        delete values.id;
        const result = await callWithConsent("/api/devices/" + encodeURIComponent(id) + "/deploy", values);
        toast("Deploy job " + (result.job || "started"));
      } else if (form.id === "pair-start-form") {
        state.lastPair = await api("/api/pair/start", { method: "POST", body: { peerId: values.peerId } });
        toast("Pairing started");
      } else if (form.id === "receive-key-form") {
        state.lastReceivedKey = await api("/api/keys/share/receive", {
          method: "POST",
          body: { address: values.address, secret: values.secret },
        });
        toast("Management key received");
      } else {
        return;
      }
      await loadAll(false);
    } catch (error) {
      toast(error.message, true);
    }
  });

  document.getElementById("refresh").addEventListener("click", function () {
    loadAll(false);
  });

  (async function start() {
    try {
      const session = await api("/api/session");
      state.csrfToken = session.csrfToken || "";
      state.user = session.user || document.body.dataset.user || "";
      await loadAll(true);
    } catch (error) {
      toast(error.message, true);
      document.getElementById("view").innerHTML = empty("Session expired. Reload to sign in again.");
    }
  })();
})();
