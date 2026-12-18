#!/usr/bin/env bash
# Standalone 72-hour Release-Candidate Soak Runner (R14)
# Runs detached from any chat session, writing periodic JSONL heartbeats and
# full test output to docs/remediation-evidence/r14/.
#
# Usage:
#   ./scripts/run-72h-soak.sh start     # Launch 72h soak in background (nohup)
#   ./scripts/run-72h-soak.sh status    # Check running PID, elapsed time, last 5 heartbeats
#   ./scripts/run-72h-soak.sh stop      # Gracefully stop running soak

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
EV_DIR="${REPO_ROOT}/docs/remediation-evidence/r14"
PID_FILE="${EV_DIR}/soak-72h.pid"
OUT_LOG="${EV_DIR}/soak-72h.out.log"
HB_LOG="${EV_DIR}/soak-72h-heartbeats.jsonl"

mkdir -p "${EV_DIR}"

cmd="${1:-status}"
case "${cmd}" in
  start)
    if [[ -f "${PID_FILE}" ]] && kill -0 "$(cat "${PID_FILE}")" 2>/dev/null; then
      echo "72h soak already running (PID $(cat "${PID_FILE}"))"
      exit 0
    fi
    echo "Starting 72h release soak at $(date -u +%Y-%m-%dT%H:%M:%SZ)..."
    (
      cd "${REPO_ROOT}/backend"
      MARMOT_SOAK_RELEASE=1 \
      MARMOT_SOAK_DURATION=72h \
      MARMOT_SOAK_LOG="${HB_LOG}" \
      nohup go test -race -v -count=1 -timeout=73h -run '^TestR14MultiTunnelSoakRunner$' ./internal/node \
        > "${OUT_LOG}" 2>&1 &
      echo $! > "${PID_FILE}"
    )
    echo "Launched PID $(cat "${PID_FILE}"). Heartbeats: ${HB_LOG}"
    ;;
  status)
    if [[ -f "${PID_FILE}" ]] && kill -0 "$(cat "${PID_FILE}")" 2>/dev/null; then
      echo "STATUS: RUNNING (PID $(cat "${PID_FILE}"))"
    else
      echo "STATUS: NOT_RUNNING"
    fi
    if [[ -f "${HB_LOG}" ]]; then
      echo "--- Last 5 heartbeats ---"
      tail -n 5 "${HB_LOG}"
    fi
    ;;
  stop)
    if [[ -f "${PID_FILE}" ]] && kill -0 "$(cat "${PID_FILE}")" 2>/dev/null; then
      kill -TERM "$(cat "${PID_FILE}")"
      echo "Sent SIGTERM to PID $(cat "${PID_FILE}")"
    else
      echo "No active soak process."
    fi
    ;;
  *)
    echo "Usage: $0 {start|status|stop}"
    exit 2
    ;;
esac
