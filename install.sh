#!/bin/sh
# tianguan installer: download the matching release archive, verify its
# checksum, install the binary, and run a doctor check.
set -eu

REPO="N0va-7/tianguan"
VERSION="${TIANGUAN_VERSION:-latest}"
INSTALL_DIR="${TIANGUAN_INSTALL_DIR:-}"

log() { printf '%s\n' "$*"; }
fatal() { printf 'install.sh: %s\n' "$*" >&2; exit 1; }
need() { command -v "$1" >/dev/null 2>&1 || fatal "missing required command: $1"; }

need uname
need curl
need tar

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"
case "$OS" in
  darwin) OS="darwin" ;;
  linux) OS="linux" ;;
  *) fatal "unsupported OS '$OS' (use the manual Windows zip download instead)" ;;
esac
case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
  *) fatal "unsupported architecture '$ARCH'" ;;
esac

if [ "$VERSION" = "latest" ]; then
  VERSION="$(curl -fsSL "https://api.github.com/repos/${REPO}/releases/latest" | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -1)"
  [ -n "$VERSION" ] || fatal "could not resolve latest release tag"
fi
case "$VERSION" in v*) ;; *) VERSION="v$VERSION" ;; esac
log "installing tianguan ${VERSION} (${OS}/${ARCH})"

WORKDIR="$(mktemp -d)"
trap 'rm -rf "$WORKDIR"' EXIT

ARCHIVE="tianguan_${VERSION#v}_${OS}_${ARCH}.tar.gz"
BASE="https://github.com/${REPO}/releases/download/${VERSION}"
curl -fsSL "${BASE}/${ARCHIVE}" -o "${WORKDIR}/${ARCHIVE}" || fatal "download failed: ${BASE}/${ARCHIVE}"
if curl -fsSL "${BASE}/checksums.txt" -o "${WORKDIR}/checksums.txt"; then
  if command -v sha256sum >/dev/null 2>&1; then
    (cd "$WORKDIR" && grep " ${ARCHIVE}\$" checksums.txt | sha256sum -c - >/dev/null) || fatal "checksum verification failed"
  elif command -v shasum >/dev/null 2>&1; then
    (cd "$WORKDIR" && grep " ${ARCHIVE}\$" checksums.txt | shasum -a 256 -c - >/dev/null) || fatal "checksum verification failed"
  else
    log "warning: neither sha256sum nor shasum found; skipping checksum verification"
  fi
else
  log "warning: checksums.txt not available; skipping checksum verification"
fi

tar -xzf "${WORKDIR}/${ARCHIVE}" -C "$WORKDIR" || fatal "failed to extract archive"
[ -f "${WORKDIR}/tianguan" ] || fatal "archive did not contain a tianguan binary"

if [ -z "$INSTALL_DIR" ]; then
  if [ -w /usr/local/bin ]; then
    INSTALL_DIR="/usr/local/bin"
  elif [ -w /usr/local ] || [ "$(id -u)" = "0" ]; then
    INSTALL_DIR="/usr/local/bin"
  else
    INSTALL_DIR="${HOME}/.local/bin"
  fi
fi
mkdir -p "$INSTALL_DIR" 2>/dev/null || true
if [ ! -w "$INSTALL_DIR" ]; then
  fatal "install directory '$INSTALL_DIR' is not writable; set TIANGUAN_INSTALL_DIR or re-run with sufficient permissions"
fi
cp "${WORKDIR}/tianguan" "${INSTALL_DIR}/tianguan" || fatal "copy to ${INSTALL_DIR} failed"
chmod 0755 "${INSTALL_DIR}/tianguan"
log "installed: ${INSTALL_DIR}/tianguan"
case ":${PATH}:" in
  *":${INSTALL_DIR}:"*) ;;
  *) log "warning: ${INSTALL_DIR} is not on your PATH" ;;
esac

if [ -x "${INSTALL_DIR}/tianguan" ]; then
  "${INSTALL_DIR}/tianguan" version || true
  "${INSTALL_DIR}/tianguan" doctor || log "doctor reported problems; see output above"
fi
log "done. next: configure an LLM provider, then run 'tianguan serve' or 'tianguan exec --local'"
