#!/usr/bin/env bash
set -euo pipefail

BIN_PATH="/usr/local/bin/marmot"
ETC_DIR="/etc/marmot"
DATA_DIR="/var/lib/marmot"
WEB_DIR="/usr/share/marmot/web"
SERVICE_FILE="/etc/systemd/system/marmot.service"
CFG_FILE="${ETC_DIR}/marmot.toml"
KEY_FILE="${ETC_DIR}/identity.key"
MARMOT_REPO="${MARMOT_REPO:-AbolfazlTafakori/Marmot}"

detect_arch() {
  case "$(uname -m)" in
    x86_64|amd64) echo "amd64" ;;
    aarch64|arm64) echo "arm64" ;;
    *) echo "error: unsupported CPU architecture $(uname -m)" >&2; exit 1 ;;
  esac
}

require_root() {
  if [[ ${EUID} -ne 0 ]]; then
    echo "error: run as root (sudo)" >&2
    exit 1
  fi
}

install_service() {
  cat >"${SERVICE_FILE}" <<'EOF'
[Unit]
Description=Marmot tunnel node
After=network-online.target
Wants=network-online.target

[Service]
User=marmot
ExecStart=/usr/local/bin/marmot run -config /etc/marmot/marmot.toml
ExecReload=/bin/kill -HUP $MAINPID
Restart=on-failure
Environment=MARMOT_RESTART_SUPERVISED=on-failure
Environment=MARMOT_UPDATE_HELPER=1
Environment=MARMOT_BUNDLED_PANEL=1
RestartSec=2s
AmbientCapabilities=CAP_NET_BIND_SERVICE CAP_NET_ADMIN CAP_NET_RAW
NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=/etc/marmot /var/lib/marmot /var/lib/marmot-update/incoming
LimitNOFILE=1048576

[Install]
WantedBy=multi-user.target
EOF
  install -d -o root -g root -m 0755 /var/lib/marmot-update
  install -d -o root -g marmot -m 0730 /var/lib/marmot-update/incoming
  if [[ ! -e /var/lib/marmot-update/result ]]; then
    printf '%s\n' '{"generation":1,"state":"idle"}' > /var/lib/marmot-update/result
    chmod 0644 /var/lib/marmot-update/result
  fi
  cat >/etc/systemd/system/marmot-update.path <<'EOF'
[Unit]
Description=Watch for a local signed update request
[Path]
# Edge-triggered. An unclaimable entry must not re-trigger without a change.
PathChanged=/var/lib/marmot-update/incoming
Unit=marmot-update.service
[Install]
WantedBy=multi-user.target
EOF
  cat >/etc/systemd/system/marmot-update.service <<'EOF'
[Unit]
Description=Consume one signed Marmot update request
StartLimitIntervalSec=10
StartLimitBurst=6
[Service]
Type=oneshot
User=root
# Bound the activation rate even when a bad client keeps writing.
ExecStartPre=/usr/bin/sleep 3
ExecStart=/usr/local/bin/marmot panel-update
TimeoutStartSec=17min
Environment=PATH=/usr/bin:/bin
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
PrivateDevices=true
ProtectKernelTunables=true
ProtectControlGroups=true
ProtectKernelModules=true
RestrictSUIDSGID=true
RestrictRealtime=true
LockPersonality=true
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6
ReadWritePaths=/usr/local/bin /var/lib/marmot-update
UMask=0077
[Install]
WantedBy=multi-user.target
EOF
  systemctl daemon-reload
  systemctl enable marmot-update.service marmot-update.path
  systemctl reset-failed marmot-update.path marmot-update.service 2>/dev/null || true
  systemctl restart marmot-update.path
  if [[ -e /var/lib/marmot-update/incoming/request || -L /var/lib/marmot-update/incoming/request ]]; then
    systemctl start --no-block marmot-update.service
  fi
}

build_or_copy() {
  local src_bin="${1:-}"
  if [[ -n "${src_bin}" && -f "${src_bin}" ]]; then
    install -m 0755 "${src_bin}" "${BIN_PATH}"
  elif [[ -f "backend/go.mod" ]]; then
    if [[ -d "frontend/dist" ]]; then
      mkdir -p "${WEB_DIR}" backend/internal/webui/dist
      cp -R frontend/dist/. "${WEB_DIR}/"
      cp -R frontend/dist/. backend/internal/webui/dist/
    elif command -v npm >/dev/null 2>&1 && [[ -f "frontend/package.json" ]]; then
      echo "Building web panel..."
      (cd frontend && npm ci --no-audit --no-fund && npm run build)
      mkdir -p "${WEB_DIR}" backend/internal/webui/dist
      cp -R frontend/dist/. "${WEB_DIR}/"
      cp -R frontend/dist/. backend/internal/webui/dist/
    fi
    echo "Building single-binary marmot (embedded web panel)..."
    (cd backend && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "${BIN_PATH}" ./cmd/marmot)
    chmod 0755 "${BIN_PATH}"
  elif command -v curl >/dev/null 2>&1; then
    local arch tmp_dir asset_url sums_url
    arch="$(detect_arch)"
    tmp_dir="$(mktemp -d)"
    asset_url="${MARMOT_RELEASE_URL:-https://github.com/${MARMOT_REPO}/releases/latest/download}/marmot-linux-${arch}.tar.gz"
    sums_url="${MARMOT_RELEASE_URL:-https://github.com/${MARMOT_REPO}/releases/latest/download}/SHA256SUMS"
    echo "Downloading ${asset_url}..."
    curl -fsSL "${asset_url}" -o "${tmp_dir}/marmot-linux-${arch}.tar.gz"
    if curl -fsSL "${sums_url}" -o "${tmp_dir}/SHA256SUMS" 2>/dev/null; then
      (cd "${tmp_dir}" && grep "marmot-linux-${arch}.tar.gz" SHA256SUMS | sha256sum -c -)
    fi
    tar -xzf "${tmp_dir}/marmot-linux-${arch}.tar.gz" -C "${tmp_dir}"
    install -m 0755 "${tmp_dir}/marmot" "${BIN_PATH}"
    rm -rf "${tmp_dir}"
  else
    echo "error: pass path to marmot binary, install curl, or run from the Marmot repository root" >&2
    exit 1
  fi
  setcap cap_net_bind_service,cap_net_admin,cap_net_raw=+ep "${BIN_PATH}" 2>/dev/null || true
}

cmd_install() {
  require_root
  local src_bin="${1:-}"
  id -u marmot >/dev/null 2>&1 || useradd --system --home "${DATA_DIR}" --shell /usr/sbin/nologin marmot
  install -d -o marmot -g marmot -m 0750 "${ETC_DIR}" "${DATA_DIR}"
  build_or_copy "${src_bin}"
  install_service

  echo "Tuning kernel sysctl parameters..."
  "${BIN_PATH}" doctor -fix || true

  if [[ ! -f "${KEY_FILE}" ]]; then
    sudo -u marmot "${BIN_PATH}" keygen -out "${KEY_FILE}" >/dev/null
    echo "Generated identity key at ${KEY_FILE}"
  fi

  if [[ ! -f "${CFG_FILE}" ]]; then
    echo ""
    echo "Run interactive setup now:"
    echo "  sudo -u marmot ${BIN_PATH} setup -config ${CFG_FILE} -key ${KEY_FILE} -data ${DATA_DIR} -web ${WEB_DIR}"
  else
    "${BIN_PATH}" check -config "${CFG_FILE}"
    systemctl enable --now marmot
  fi
}

cmd_update() {
  require_root
  local new_bin="${1:-}"
  if [[ -z "${new_bin}" || ! -f "${new_bin}" ]]; then
    echo "usage: $0 update /path/to/new/marmot" >&2
    exit 1
  fi
  # Check the candidate before replacing any installed file. Keep the
  # existing identity, TOML and data directory on upgrades.
  "${new_bin}" check -config "${CFG_FILE}"
  local bak_bin
  bak_bin="${BIN_PATH}.bak.$(date +%s)"
  cp -a "${BIN_PATH}" "${bak_bin}"
  # Inherit the rollback trap inside install_service.
  set -E
  trap 'mv -f "${bak_bin}" "${BIN_PATH}"' ERR
  install -m 0755 "${new_bin}" "${BIN_PATH}"
  setcap cap_net_bind_service,cap_net_admin,cap_net_raw=+ep "${BIN_PATH}" 2>/dev/null || true

  # Older installations have neither the watcher nor the helper units.
  install_service
  trap - ERR
  set +E
  if systemctl restart marmot; then
    for _ in $(seq 1 15); do
      if "${BIN_PATH}" health -config "${CFG_FILE}" >/dev/null 2>&1; then
        echo "Update healthy; removing backup ${bak_bin}"
        rm -f "${bak_bin}"
        exit 0
      fi
      sleep 1
    done
  fi

  echo "ERROR: new binary failed health check; rolling back to ${bak_bin}" >&2
  mv -f "${bak_bin}" "${BIN_PATH}"
  systemctl restart marmot
  exit 1
}

case "${1:-install}" in
  install) if (( $# )); then shift; fi; cmd_install "${1:-}" ;;
  update)  shift; cmd_update "${1:-}" ;;
  *) echo "usage: $0 [install [binary] | update <binary>]" >&2; exit 1 ;;
esac
