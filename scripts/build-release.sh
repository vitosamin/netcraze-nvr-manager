#!/bin/sh
#
# Build release archives and Entware-compatible IPK packages for Netcraze NVR
# Manager. Requires Go 1.24+, tar, gzip, sha256sum, md5sum, du, sed.
#
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$ROOT"
VERSION=${VERSION:-$(cat VERSION)}
GO=${GO:-go}
COMMIT=${COMMIT:-$(git rev-parse --short HEAD 2>/dev/null || echo dev)}
BUILD_DATE=${BUILD_DATE:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}
DIST=${DIST:-$ROOT/dist}
TMP=${TMPDIR:-/tmp}/netcraze-nvr-build-$$
export CGO_ENABLED=0

cleanup() { rm -rf "$TMP"; }
trap cleanup EXIT HUP INT TERM
mkdir -p "$TMP" "$DIST"

LDFLAGS="-s -w -X main.version=$VERSION -X main.commit=$COMMIT -X main.buildDate=$BUILD_DATE"

copy_common() {
  stage=$1
  mkdir -p "$stage/bin"
  cp installer/install.sh "$stage/install.sh"
  chmod 755 "$stage/install.sh"
  if [ -f install-github.sh ]; then
    cp install-github.sh "$stage/install-github.sh"
    chmod 755 "$stage/install-github.sh"
  fi
  cp installer/S99netcraze-nvr.in "$stage/S99netcraze-nvr.in"
  cp VERSION "$stage/VERSION"
  cp LICENSE "$stage/LICENSE"
  cp THIRD_PARTY_NOTICES.md "$stage/THIRD_PARTY_NOTICES.md"
  [ -f README.md ] && cp README.md "$stage/README.md"
  [ -f QUICKSTART.md ] && cp QUICKSTART.md "$stage/QUICKSTART.md"
  if [ -d docs ]; then
    cp -R docs "$stage/docs"
  fi
  if [ -f scripts/loadtest.py ]; then
    mkdir -p "$stage/scripts"
    cp scripts/loadtest.py "$stage/scripts/loadtest.py"
    chmod 755 "$stage/scripts/loadtest.py"
  fi
}

build_ipk() {
  stage=$1
  repo_arch=$2
  ipk_arch=$3
  feed_dir="$DIST/feed/$repo_arch"
  ipk_name="netcraze-nvr_${VERSION}-1_${ipk_arch}.ipk"
  work="$TMP/ipk-$repo_arch"
  rm -rf "$work"
  mkdir -p "$work/data/opt/sbin" "$work/data/opt/etc/init.d" "$work/data/opt/share/netcraze-nvr" "$work/control"
  cp "$stage/bin/netcraze-nvr" "$work/data/opt/sbin/netcraze-nvr"
  chmod 755 "$work/data/opt/sbin/netcraze-nvr"
  sed "s|@PREFIX@|/opt|g" installer/S99netcraze-nvr.in > "$work/data/opt/etc/init.d/S99netcraze-nvr"
  chmod 755 "$work/data/opt/etc/init.d/S99netcraze-nvr"
  cp VERSION LICENSE THIRD_PARTY_NOTICES.md "$work/data/opt/share/netcraze-nvr/"
  chmod 600 "$work/data/opt/share/netcraze-nvr/"* 2>/dev/null || true
  chmod 644 "$work/data/opt/share/netcraze-nvr/"* 2>/dev/null || true
  tar -C "$work/data" --owner=0 --group=0 --numeric-owner -czf "$work/data.tar.gz" ./opt
  size=$(du -sk "$work/data/opt" | awk '{print $1 * 1024}')
  cat > "$work/control/control" <<EOF
Package: netcraze-nvr
Version: ${VERSION}-1
Depends: ffmpeg, ffprobe, go2rtc
Source: netcraze-nvr-manager
SourceName: netcraze-nvr-manager
License: MIT
Maintainer: vitosamintm
Section: net
Architecture: ${ipk_arch}
Installed-Size: ${size}
Description: Local NVR manager for Netcraze routers (Go, FFmpeg, go2rtc)
EOF
  cat > "$work/control/postinst" <<'EOF'
#!/bin/sh
[ -n "${IPKG_INSTROOT:-}" ] && exit 0
mkdir -p /opt/etc/netcraze-nvr /opt/var/netcraze-nvr /tmp/netcraze-nvr 2>/dev/null || true
chmod 700 /opt/etc/netcraze-nvr /opt/var/netcraze-nvr /tmp/netcraze-nvr 2>/dev/null || true
if [ -x /opt/etc/init.d/S99netcraze-nvr ]; then
  /opt/etc/init.d/S99netcraze-nvr start >/dev/null 2>&1 || true
fi
exit 0
EOF
  cat > "$work/control/prerm" <<'EOF'
#!/bin/sh
[ -n "${IPKG_INSTROOT:-}" ] && exit 0
if [ -x /opt/etc/init.d/S99netcraze-nvr ]; then
  /opt/etc/init.d/S99netcraze-nvr stop >/dev/null 2>&1 || true
fi
exit 0
EOF
  chmod 755 "$work/control/postinst" "$work/control/prerm"
  tar -C "$work/control" --owner=0 --group=0 --numeric-owner -czf "$work/control.tar.gz" ./control ./postinst ./prerm
  printf '2.0\n' > "$work/debian-binary"
  tar -C "$work" --owner=0 --group=0 --numeric-owner -czf "$DIST/$ipk_name" ./debian-binary ./data.tar.gz ./control.tar.gz
  mkdir -p "$feed_dir"
  cp "$DIST/$ipk_name" "$feed_dir/$ipk_name"
  {
    cat "$work/control/control"
    echo "Filename: $ipk_name"
    echo "Size: $(wc -c < "$DIST/$ipk_name" | awk '{print $1}')"
    echo "SHA256sum: $(sha256sum "$DIST/$ipk_name" | awk '{print $1}')"
    echo "MD5Sum: $(md5sum "$DIST/$ipk_name" | awk '{print $1}')"
    echo
  } >> "$feed_dir/Packages"
}

build_one() {
  label=$1 suffix=$2 goos=$3 goarch=$4 goarm=$5 gomips=$6 repo_arch=$7 ipk_arch=$8
  stage="$TMP/$label"
  rm -rf "$stage"
  copy_common "$stage"
  printf '%s\n' "$repo_arch" > "$stage/ARCH"
  echo "==> $label ($goos/$goarch${goarm:+/arm$goarm}${gomips:+/$gomips})"
  env_args="GOOS=$goos GOARCH=$goarch"
  [ -n "$goarm" ] && env_args="$env_args GOARM=$goarm"
  [ -n "$gomips" ] && env_args="$env_args GOMIPS=$gomips"
  env $env_args "$GO" build -trimpath -ldflags "$LDFLAGS" -o "$stage/bin/netcraze-nvr" ./cmd/netcraze-nvr
  chmod 755 "$stage/bin/netcraze-nvr"
  chmod 644 "$stage/ARCH" "$stage/VERSION"
  (cd "$stage" && tar -czf "$DIST/netcraze-nvr_${VERSION}_linux_${suffix}.tar.gz" .)
  if [ -n "$ipk_arch" ]; then
    build_ipk "$stage" "$repo_arch" "$ipk_arch"
  fi
}

mkdir -p "$DIST/feed"
build_one amd64 amd64 linux amd64 "" "" x86_64 ""
build_one arm64 arm64 linux arm64 "" "" aarch64-k3.10 aarch64-3.10
build_one armv7 armv7 linux arm 7 "" armv7sf-k3.2 armv7-3.2
build_one mipsel mipsel linux mipsle "" softfloat mipselsf-k3.4 mipsel-3.4

for dir in "$DIST"/feed/*; do
  [ -d "$dir" ] || continue
  [ -f "$dir/Packages" ] || continue
  gzip -c "$dir/Packages" > "$dir/Packages.gz"
done

(
  cd "$DIST"
  find . -type f ! -name SHA256SUMS -print | sort | while read -r f; do
    sha256sum "$f"
  done
) > "$DIST/SHA256SUMS"

echo "==> Готово: $DIST"
ls -lh "$DIST" | sed '1d'
